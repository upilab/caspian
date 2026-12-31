//go:build linux

// Building a project image in the builder VM.
//
// The builder starts with the builder disk, the org's build cache and a blank disk, its network
// restricted to the rules of the build's entries (build.services), and builds the Containerfile and its
// context with Buildah.
//
// Key responsibilities:
//
//   - Checks: refuses to replace an existing version unless forced, and one an instance uses
//     unless its instances are recreated; suggests the next version.
//   - Start: the components and the org's build cache, locked so two builds of one org never
//     share it; a refusal by memory explains that the builder has resources of its own.
//   - Job: sends the build's header, the org's base when the builder needs it, and the context;
//     copies the log to the output and build.log, keeping the result, the dev user and the image
//     ID.
//   - Image: stores the disk the guest wrote, cut to its file system's size.

package image

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"caspian/internal/config"
	"caspian/internal/network"
	"caspian/internal/protocol"
	"caspian/internal/scheduler"
	"caspian/internal/selfupdate"
	"caspian/internal/state"
	"caspian/internal/ui"
	"caspian/internal/vm"
	"caspian/internal/vm/cloudhypervisor"
)

// Sizes of the sparse disks of a build; they take only the space they use.
const (
	cacheDiskSize  = 64 << 30
	outputDiskSize = 64 << 30
)

// guestTimeout is how long the builder may take to boot and ask for its job,
// and to power off after it.
const guestTimeout = 2 * time.Minute

// BuildOptions say what to build.
type BuildOptions struct {
	// Config is the project's merged configuration.
	Config config.Config
	// Home is ~/.caspian, which holds the components.
	Home state.Home
	// Manifest names the components this Caspian needs.
	Manifest selfupdate.Manifest
	// Force builds an existing version again.
	Force bool
	// NoCache builds every layer again, instead of reusing the org's build
	// cache, so that packages come fresh.
	NoCache bool
	// BeforeReplace, when set, is called once a new build is ready and before
	// it replaces the stored version. A caller that sets it takes care of
	// the instances on that version (it stops them, then recreates them);
	// without it, a version that instances use is never replaced, since
	// their overlays only fit the build they were created on.
	BeforeReplace func() error
	// Caspian is this Caspian's version, recorded with the image.
	Caspian string
	// Output receives the build log as it happens.
	Output io.Writer
}

// Build builds the project's image in the builder VM and stores it.
func Build(ctx context.Context, o BuildOptions) (Info, error) {
	c := o.Config
	ref, err := ParseRef(c.Project.Image, c.Org)
	if err != nil {
		return Info{}, err
	}
	store := Store{Paths: c.Paths}
	if err := checkReplace(store, ref, o.Force, o.BeforeReplace != nil); err != nil {
		return Info{}, err
	}
	backend, builderDisk, err := components(ctx, o)
	if err != nil {
		return Info{}, err
	}
	// One build of an org at a time: what follows is decided under the lock,
	// so a build that waited sees what the other one stored.
	cache, err := lockCache(ctx, c.Paths.BuildCache(c.Org), o.Output)
	if err != nil {
		return Info{}, err
	}
	defer func() { _ = cache.Close() }()
	if !o.Force {
		if info, err := store.Get(ref); err == nil {
			ui.New(o.Output).Step("Reused", ref.String(), "another command built it meanwhile")
			return info, nil
		}
	}
	ui.New(o.Output).Doing("Building", ref.String(), "in the builder VM")
	containerfile := c.Project.Containerfile
	contextDir := filepath.Dir(containerfile)
	hash, err := Hash(ctx, contextDir)
	if err != nil {
		return Info{}, fmt.Errorf("build context %s: %w", contextDir, err)
	}
	if hash, err = withTools(hash, c); err != nil {
		return Info{}, err
	}
	// A Containerfile that starts from the base needs the org's base, whose
	// version counts toward the image's hash.
	var base *baseSource
	if fromBase, err := StartsFromBase(containerfile); err != nil {
		return Info{}, err
	} else if fromBase {
		if base, err = orgBaseSource(ctx, o.Home, c.Org); err != nil {
			return Info{}, err
		}
		defer base.cleanup()
		hash = withBase(hash, base.version)
	}

	// The build happens in a folder next to the image's, moved into place
	// only when it succeeded.
	work := filepath.Join(store.Paths.Images(ref.Org), ref.Name, WorkPrefix+ref.Version)
	if err := os.RemoveAll(work); err != nil {
		return Info{}, err
	}
	if err := os.MkdirAll(work, 0o755); err != nil {
		return Info{}, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	output := filepath.Join(work, DiskFile)
	if err := createSparse(output, outputDiskSize); err != nil {
		return Info{}, err
	}
	start := time.Now()
	dev, err := runBuilder(ctx, o, backend, buildDisks{builder: builderDisk, cache: cache.Name(), output: output},
		work, contextDir, filepath.Base(containerfile), base)
	if err != nil {
		return Info{}, err
	}
	size, err := shrinkToFileSystem(output)
	if err != nil {
		return Info{}, err
	}
	info := Info{
		Org: ref.Org, Name: ref.Name, Version: ref.Version, Hash: hash, Containerfile: containerfile,
		Built: time.Now().UTC().Truncate(time.Second), BuildSeconds: time.Since(start).Seconds(),
		Size: size, Caspian: o.Caspian, DevUID: dev.uid, DevGID: dev.gid, ImageID: dev.imageID,
	}
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return Info{}, err
	}
	if err := os.WriteFile(filepath.Join(work, InfoFile), append(data, '\n'), 0o644); err != nil {
		return Info{}, err
	}
	if err := os.Chmod(output, 0o444); err != nil {
		return Info{}, err
	}
	if o.BeforeReplace != nil {
		if err := o.BeforeReplace(); err != nil {
			return Info{}, err
		}
	}
	if err := os.RemoveAll(store.Dir(ref)); err != nil {
		return Info{}, err
	}
	if err := os.Rename(work, store.Dir(ref)); err != nil {
		return Info{}, err
	}
	ui.New(o.Output).Step("Built", ref.String(), fmt.Sprintf("%.0f s, %d MB", info.BuildSeconds, info.Size>>20))
	return info, nil
}

// checkReplace refuses to build a version that exists, unless forced, and
// never replaces one an instance uses, since its overlay only fits that
// build, unless the caller recreates those instances (recreates).
func checkReplace(store Store, ref Ref, force, recreates bool) error {
	_, err := store.Get(ref)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !force {
		return ui.WithHelp(fmt.Errorf("image %s already exists", ref),
			fmt.Sprintf("bump the version in caspian.yaml (project.image: %q), or build this one again:\n"+
				"`caspian image build --force`", ref.Name+":"+nextVersion(ref.Version)))
	}
	users, err := store.UsedBy(ref)
	if err != nil {
		return err
	}
	if len(users) > 0 && !recreates {
		return ui.WithHelp(fmt.Errorf("image %s is used by %s, whose overlays only fit this build", ref,
			strings.Join(users, ", ")), "bump the version in caspian.yaml instead")
	}
	return nil
}

// nextVersion suggests the version after v: the next number for a number,
// and <version>.1 otherwise.
func nextVersion(v string) string {
	if n, err := strconv.Atoi(v); err == nil {
		return strconv.Itoa(n + 1)
	}
	return v + ".1"
}

// components makes sure the components are stored (downloading the missing
// ones) and returns the backend that uses them and the builder disk.
func components(ctx context.Context, o BuildOptions) (*cloudhypervisor.Backend, string, error) {
	m := o.Manifest
	if m.Development() {
		return nil, "", errors.New("this development build has no component manifest, so it has no builder; " +
			"install a local build (scripts/build.py) or a release")
	}
	needed := selfupdate.Manifest{Version: m.Version}
	for _, name := range BuilderComponents {
		if c, ok := m.Find(name); ok {
			needed.Components = append(needed.Components, c)
		}
	}
	if err := selfupdate.Ensure(ctx, o.Home, selfupdate.DefaultSource(), needed, o.Output); err != nil {
		return nil, "", err
	}
	path := func(name string) string {
		c, _ := m.Find(name)
		return selfupdate.Path(o.Home, c)
	}
	backend := &cloudhypervisor.Backend{
		Hypervisor: path("cloud-hypervisor"),
		Kernel:     path("kernel"),
		Initramfs:  path("initramfs"),
	}
	return backend, path("builder"), nil
}

// UnfinishedBuilds returns the work folders that stopped builds left in an
// org's images: a build removes its own when it ends, but a second Ctrl-C
// quits at once. It holds the org's build-cache lock, so no build of the org
// starts meanwhile, until release is called; while a build of the org runs it
// returns none. An org without a build cache never built anything.
func UnfinishedBuilds(paths state.Paths, org string) (folders []string, release func(), err error) {
	f, err := os.OpenFile(paths.BuildCache(org), os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, func() {}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, func() {}, nil
		}
		return nil, nil, err
	}
	folders, err = filepath.Glob(filepath.Join(paths.Images(org), "*", WorkPrefix+"*"))
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return folders, func() { _ = f.Close() }, nil
}

// lockCache opens the org's build-cache disk, creating it if needed, and
// locks it: two builds of one org never share Buildah's storage at once. It
// waits for another build until ctx ends (Ctrl-C).
func lockCache(ctx context.Context, path string, progress io.Writer) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	// Never through a symbolic link: the cache disk is written as root in
	// the builder VM.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return nil, err
	}
	for waited := false; ; waited = true {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return nil, err
		}
		if !waited {
			ui.New(progress).Note("waiting for another build of this org to finish")
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	if info, err := f.Stat(); err == nil && info.Size() == 0 {
		// A new cache: the guest formats it on first use.
		if err := f.Truncate(cacheDiskSize); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	return f, nil
}

// createSparse creates an empty sparse file of the given size.
func createSparse(path string, size int64) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// builderMemoryHelp explains a refusal by memory: the builder is a VM of its
// own, with build.resources' vCPUs and memory, and the user can make room for it.
func builderMemoryHelp(err error, c config.Config) error {
	var full *scheduler.FullError
	if !errors.As(err, &full) {
		return err
	}
	full.Need = fmt.Sprintf("building %s/%s runs a builder VM that needs at least %s of memory "+
		"(build.resources.memory_min)", c.Org, c.Project.Image, scheduler.Size(c.Build.MemoryMin))
	return ui.WithHelp(err, "stop an instance to free its memory (`caspian stop <name>`), give the builder a "+
		"smaller build.resources.memory_min in caspian.yaml, or raise limits.memory in ~/.caspian/host.yaml")
}

// buildDisks are the disks of the builder VM.
type buildDisks struct {
	builder, cache, output string
}

// runBuilder runs the builder VM: it serves the build's network, sends the
// job and copies the log to the output and to build.log.
func runBuilder(ctx context.Context, o BuildOptions, backend *cloudhypervisor.Backend, disks buildDisks,
	work, contextDir, containerfile string, base *baseSource) (devUser, error) {
	c := o.Config
	handler, closeLog, err := buildNetwork(c.Build.Allow, filepath.Join(work, NetLogFile))
	if err != nil {
		return devUser{}, err
	}
	defer closeLog()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The builder, a VM with build.resources' vCPUs and memory, takes part in the memory
	// balance like an instance: the running sandboxes give it memory that they do not use,
	// and get it back when the build ends.
	runDir := c.Paths.BuildRun(c.Org, c.Project.Name)
	name := "build of " + c.Org + "/" + c.Project.Image
	given, err := scheduler.Reserve(ctx, c.Paths.Run, runDir, c.Limits.Memory, scheduler.Sandbox{Name: name,
		PID: os.Getpid(), Memory: c.Build.Memory, MemoryMin: c.Build.MemoryMin,
		Components: o.Manifest.Versions(BuilderComponents...)}, backend.Attach)
	if err != nil {
		return devUser{}, builderMemoryHelp(err, c)
	}
	defer scheduler.Release(c.Paths.Run, runDir, c.Limits.Memory, backend.Attach)
	sandbox, err := backend.Start(ctx, vm.Spec{
		Name:         "builder for " + c.Project.Image,
		Builder:      true,
		CPUs:         c.Build.CPU,
		Memory:       c.Build.Memory,
		MemoryAtBoot: given,
		Disks: []vm.Disk{
			{Role: protocol.DiskBuilder, Path: disks.builder, ReadOnly: true},
			{Role: protocol.DiskCache, Path: disks.cache},
			{Role: protocol.DiskOutput, Path: disks.output},
		},
		Ports:  []uint32{protocol.PortTCP, protocol.PortDNS, protocol.PortBuild},
		RunDir: runDir,
	})
	if err != nil {
		return devUser{}, err
	}
	defer func() { _ = sandbox.Stop() }()
	go handler.Serve(sandbox.Listener(protocol.PortTCP), sandbox.Listener(protocol.PortDNS))

	logFile, err := os.Create(filepath.Join(work, BuildLogFile))
	if err != nil {
		return devUser{}, err
	}
	defer func() { _ = logFile.Close() }()
	toolsYAML, err := toolsArg(o.Config)
	if err != nil {
		return devUser{}, err
	}
	result, err := runJob(ctx, sandbox, contextDir, containerfile, base, o.NoCache, toolsYAML,
		io.MultiWriter(o.Output, logFile))
	if err != nil {
		return devUser{}, err
	}
	if !result.succeeded {
		return devUser{}, errors.New("the build failed; see the log above")
	}
	// The builder powers itself off once the image is written.
	stopped := make(chan error, 1)
	go func() { stopped <- sandbox.Wait() }()
	select {
	case err := <-stopped:
		return result.dev, err
	case <-time.After(guestTimeout):
		return devUser{}, errors.New("the builder did not stop after the build")
	}
}

// buildNetwork returns the network handler of a build, restricted to the
// build's allow rules and logging to path, and a function that closes the log.
func buildNetwork(allow []string, path string) (*network.Handler, func(), error) {
	rules, err := network.ParseRules(allow, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("build.services, network.allow: %w", err)
	}
	upstream, err := network.HostResolver("/etc/resolv.conf")
	if err != nil {
		return nil, nil, err
	}
	logFile, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, nil, err
	}
	log := network.NewLogger(logFile)
	log.MaxBytes = network.MaxNetLog
	names := network.NewNameTable()
	handler := &network.Handler{
		Rules: rules, Names: names, Log: log, SniffWait: 300 * time.Millisecond,
		DNS: &network.DNS{Rules: rules, Names: names, Log: log, Upstream: upstream},
	}
	return handler, func() { _ = logFile.Close() }, nil
}

// devUser is the dev user's uid and gid in a built image.
type devUser struct {
	uid, gid int
	// imageID is Buildah's ID of the built image.
	imageID string
}

// jobResult is what the builder reported about a build.
type jobResult struct {
	succeeded bool
	dev       devUser
}

// imageIDPattern is an image ID as Buildah prints it.
var imageIDPattern = regexp.MustCompile(`^(sha256:)?[0-9a-f]{12,64}$`)

// runJob waits for the builder's connection, sends the build's header, with
// the tools' build argument (see toolsArg), and context, and copies the log
// to out. It reports whether the guest said the build succeeded, and the dev
// user's uid and gid in the image. When ctx ends (Ctrl-C), the builder stops
// (see runBuilder), which ends the connection.
func runJob(ctx context.Context, sandbox vm.Sandbox, contextDir, containerfile string, base *baseSource, noCache bool,
	toolsArg string, out io.Writer) (jobResult, error) {
	listener := sandbox.Listener(protocol.PortBuild)
	accepted := make(chan net.Conn, 1)
	go func() {
		if conn, err := listener.Accept(); err == nil {
			accepted <- conn
		}
	}()
	var conn net.Conn
	select {
	case conn = <-accepted:
	case <-ctx.Done():
		return jobResult{}, ctx.Err()
	case <-time.After(guestTimeout):
		return jobResult{}, errors.New("the builder did not start; its console log is in " +
			filepath.Dir(listener.Addr().String()))
	}
	defer func() { _ = conn.Close() }()
	header := protocol.BuildHeader{Containerfile: containerfile, NoCache: noCache, Tools: toolsArg}
	if base != nil {
		header.BaseImage, header.BaseVersion = BaseImage, base.version
	}
	if err := protocol.WriteBuildHeader(conn, header); err != nil {
		return jobResult{}, err
	}
	reader := bufio.NewReader(conn)
	if base != nil {
		if err := sendBase(ctx, conn, reader, base, out); err != nil {
			return jobResult{}, fmt.Errorf("send %s: %w", BaseImage, err)
		}
	}
	if err := WriteTar(ctx, conn, contextDir); err != nil {
		return jobResult{}, fmt.Errorf("send the build context: %w", err)
	}
	if unix, ok := conn.(*net.UnixConn); ok {
		_ = unix.CloseWrite()
	}
	return readJobLog(reader, out)
}

// shrinkToFileSystem cuts a disk to the size of the ext4 file system on it,
// read from its superblock, and returns that size.
func shrinkToFileSystem(path string) (int64, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	super := make([]byte, 1024)
	if _, err := f.ReadAt(super, 1024); err != nil {
		return 0, err
	}
	if binary.LittleEndian.Uint16(super[0x38:]) != 0xEF53 {
		return 0, errors.New("the builder wrote no ext4 file system")
	}
	blocks := int64(binary.LittleEndian.Uint32(super[0x04:]))
	const feature64bit = 0x80
	if binary.LittleEndian.Uint32(super[0x60:])&feature64bit != 0 {
		blocks |= int64(binary.LittleEndian.Uint32(super[0x150:])) << 32
	}
	size := blocks * (1024 << binary.LittleEndian.Uint32(super[0x18:]))
	return size, f.Truncate(size)
}

// sendBase answers the builder's question about the org's base: when it
// needs to build it, the size of the base's folder as a tar stream, then the
// stream, follow.
func sendBase(ctx context.Context, conn net.Conn, reader *bufio.Reader, base *baseSource, out io.Writer) error {
	answer, err := reader.ReadString('\n')
	if err != nil {
		return err
	}
	switch strings.TrimSpace(answer) {
	case protocol.BasePresent:
		ui.New(out).Step("Reused", BaseImage, base.version+" · in the build cache")
		return nil
	case protocol.BaseNeeded:
	default:
		return fmt.Errorf("unexpected answer %q", answer)
	}
	var archive bytes.Buffer
	if err := WriteTar(ctx, &archive, base.dir); err != nil {
		return err
	}
	source := "Caspian's default"
	if base.own {
		source = "the org's " + base.dir
	}
	ui.New(out).Doing("Building", BaseImage, base.version+" · from "+source)
	if _, err := fmt.Fprintf(conn, "%d\n", archive.Len()); err != nil {
		return err
	}
	_, err = io.Copy(conn, &archive)
	return err
}

// readJobLog reads the builder's log: it keeps what the builder reports (the
// dev user, the image ID, the result) and writes the rest to out.
func readJobLog(reader io.Reader, out io.Writer) (jobResult, error) {
	var result jobResult
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if ids, found := strings.CutPrefix(line, protocol.BuildDevPrefix+" "); found {
			_, _ = fmt.Sscanf(ids, "%d %d", &result.dev.uid, &result.dev.gid)
			continue
		}
		if id, found := strings.CutPrefix(line, protocol.BuildImagePrefix+" "); found {
			// The ID is shown later, so only an ID is kept.
			if imageIDPattern.MatchString(id) {
				result.dev.imageID = id
			}
			continue
		}
		// The log comes from the builder, where the Containerfile's steps run:
		// what reaches the terminal is printable text only, never control
		// sequences that could retitle the window or write the clipboard.
		if outcome, found := strings.CutPrefix(line, protocol.BuildResultPrefix+" "); found {
			result.succeeded = outcome == "ok"
			if !result.succeeded {
				_, _ = fmt.Fprintln(out, "build "+ui.Clean(outcome))
			}
			continue
		}
		_, _ = fmt.Fprintln(out, ui.Clean(line))
	}
	return result, scanner.Err()
}
