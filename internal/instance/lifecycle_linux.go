//go:build linux

// The lifecycle of instances.
//
// The commands `create`, `start`, `stop`, `rm`, `restart` and `recreate`, and the start of each
// instance's host process, run here.
//
// Key responsibilities:
//
//   - Create: builds the image version of caspian.yaml when it is missing, and makes the
//     instance's folder, its blank sparse disks and its record. It starts nothing.
//   - Start: puts an instance in the background, starting it when it is stopped: it checks the
//     mounts' host folders, balances the memory, grows the disks, starts the host process and
//     waits until the guest has booted, then writes the SSH configuration. A connection starts a
//     stopped instance the same way, outside the background (presence_linux.go).
//   - Stop and remove: takes an instance out of the background, powers the guest off cleanly
//     once nothing keeps it running or at once, unmounts its SSHFS mounts, and deletes the
//     instance with its disks; the image stays.
//   - Recreate and rebuild: a new, empty overlay on the image version of caspian.yaml, keeping
//     work.img; instances in the background that were stopped for it start again afterwards.

package instance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"caspian/internal/image"
	"caspian/internal/protocol"
	"caspian/internal/scheduler"
	"caspian/internal/selfupdate"
	"caspian/internal/ssh"
	"caspian/internal/state"
	"caspian/internal/ui"
	"caspian/internal/vm"
	"caspian/internal/vm/cloudhypervisor"
)

// Timeouts of the lifecycle.
const (
	// bootTimeout is how long a guest has to report that it booted. A start takes about a
	// second, and each boot hook may take 30 s. After it, the host process stops the instance
	// and keeps the logs of that boot (see keepFailedBoot).
	bootTimeout = time.Minute
	stopTimeout = 45 * time.Second // until the host process has stopped the VM
)

// ensureImage builds the image version of caspian.yaml when it is missing,
// from the project's configuration, as `caspian image build` does, so the
// instance that happens to build it changes nothing in it.
func (m Manager) ensureImage(ctx context.Context) (image.Ref, error) {
	ref, err := m.imageRef()
	if err != nil {
		return image.Ref{}, err
	}
	_, err = image.Store{Paths: m.Config.Paths}.Get(ref)
	if !errors.Is(err, fs.ErrNotExist) {
		return ref, err
	}
	project, err := m.projectConfig()
	if err != nil {
		return ref, err
	}
	_, err = image.Build(ctx, image.BuildOptions{
		Config: project, Home: m.Home, Manifest: m.Manifest, Caspian: m.Caspian, Output: m.Out,
	})
	return ref, err
}

// DiskUse returns the space an instance's disks take on the host: its
// system layer (overlay.img) and its work disk (work.img), which are sparse.
func DiskUse(paths state.Paths, id ID) (system, work int64) {
	used := func(name string) int64 {
		info, err := os.Stat(filepath.Join(DirsOf(paths, id).State, name))
		if err != nil {
			return 0
		}
		return allocated(info)
	}
	return used(overlayFile), used(workFile)
}

// allocated returns the space a file takes on the host: less than its size
// for a sparse file, such as a disk.
func allocated(info fs.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Blocks * 512
	}
	return info.Size()
}

// warnIfInputsChanged warns when the image version caspian.yaml names was
// built from other files than its Containerfile, build context and the org's
// base now hold, or from other tools than the configuration names when the
// Containerfile installs them: the version was not bumped after a change.
func (m Manager) warnIfInputsChanged(ctx context.Context, ref image.Ref, info image.Info) {
	current, err := m.imageRef()
	if err != nil || ref != current {
		return // an instance behind caspian.yaml; `caspian status` says so
	}
	project, err := m.projectConfig()
	if err != nil {
		return
	}
	hash, err := image.InputsHash(ctx, project, m.Home)
	if err != nil || hash == info.Hash {
		return
	}
	ui.New(m.Out).Warn(fmt.Sprintf("the Containerfile of %s, its build context, the org's base or the tools it "+
		"installs changed since it was built", ref), "bump the version in caspian.yaml and run `caspian recreate`, "+
		"or rebuild this version with `caspian image build --force`")
}

// Create creates an instance, building the image if needed. It does not start it: a
// connection or `caspian start` does.
func (m Manager) Create(ctx context.Context, id ID) error {
	d := m.dirs(id)
	found, err := exists(d)
	if err != nil {
		return err
	}
	if found {
		return ui.WithHelp(fmt.Errorf("instance %s exists", id), fmt.Sprintf("start it with `caspian start %s`", id))
	}
	// The checks come first, so a refused instance leaves nothing behind.
	if err := m.checkMounts(); err != nil {
		return err
	}
	if _, err := hostTimezone(m.Config.Timezone); err != nil {
		return err
	}
	ref, err := m.create(ctx, id)
	if err != nil {
		return err
	}
	if err := RecordProject(m.Config.Paths, id.Org, id.Project, m.SetupDir); err != nil {
		return err
	}
	if err := m.setUpSSH(); err != nil {
		return err
	}
	out := ui.New(m.Out)
	out.Step("Created", id.String(), fmt.Sprintf("%s · ssh `%s`", ref, SSHName(m.Config.Paths, id)))
	out.Note(fmt.Sprintf("`caspian shell %s` starts it until the shell ends, and `caspian start %s` in the "+
		"background.", id.Name, id.Name))
	return nil
}

// Start puts an instance in the background, where it runs until `caspian stop`: it starts a
// stopped instance, and keeps one that runs for its connections.
func (m Manager) Start(ctx context.Context, id ID) error {
	d := m.dirs(id)
	if found, err := exists(d); err != nil || !found {
		return errors.Join(err, ui.WithHelp(fmt.Errorf("there is no instance %s", id),
			fmt.Sprintf("create it with `caspian create %s`", id)))
	}
	unlock, err := lockStart(ctx, d)
	if err != nil {
		return err
	}
	defer unlock()
	// An instance that stops cannot go to the background: wait for the stop to end, and start it.
	deadline := time.Now().Add(stopTimeout)
	for {
		if _, running := Running(d); !running {
			return m.start(ctx, id, true)
		}
		err := toBackground(d)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			return ui.WithHelp(fmt.Errorf("the host process of %s does not answer: %w", id, err),
				fmt.Sprintf("stop it and start it again with `caspian restart --now %s`", id))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retryWait):
		}
	}
	if err := waitUntilReady(ctx, d); err != nil {
		return err
	}
	ui.New(m.Out).Step("Running", id.String(), "in the background, until `caspian stop`")
	return nil
}

// create makes a new instance's folder, its blank disks and its record, and returns its image.
func (m Manager) create(ctx context.Context, id ID) (image.Ref, error) {
	ref, err := m.ensureImage(ctx)
	if err != nil {
		return ref, err
	}
	d := m.dirs(id)
	if err := os.MkdirAll(d.State, 0o700); err != nil {
		return ref, err
	}
	for file, size := range m.diskSizes() {
		if err := createDisk(filepath.Join(d.State, file), size); err != nil {
			return ref, err
		}
	}
	return ref, writeJSON(filepath.Join(d.State, recordFile), Record{
		Org: id.Org, Project: id.Project, Name: id.Name, Image: ref.String(), SetupDir: m.SetupDir,
		Created: time.Now().UTC().Truncate(time.Second),
	})
}

// diskSizes returns the size of each of an instance's disks: work.img's is
// resources.disk, overlay.img's resources.system_disk, which
// defaults.yaml sets (40GB and 20GB).
func (m Manager) diskSizes() map[string]int64 {
	return map[string]int64{workFile: m.Config.Resources.Disk, overlayFile: m.Config.Resources.SystemDisk}
}

// growDisks makes an instance's disks as big as the configuration says, when
// it says more than before; the guest then grows their file systems as it
// mounts them. A disk is never made smaller, which would cut its files: a
// smaller setting gets a warning. The disks are sparse, so growing them takes
// no space.
func (m Manager) growDisks(id ID) error {
	d := m.dirs(id)
	out := ui.New(m.Out)
	for _, disk := range []struct{ file, name, key, smaller string }{
		{workFile, "work disk (/work and the home)", "disk", "Caspian never makes a disk smaller"},
		{overlayFile, "system disk (/)", "system_disk", "`caspian recreate` gives it the new size"},
	} {
		path := filepath.Join(d.State, disk.file)
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		want := m.diskSizes()[disk.file]
		switch {
		case want > info.Size():
			if err := os.Truncate(path, want); err != nil {
				return fmt.Errorf("grow the %s of %s: %w", disk.name, id, err)
			}
			out.Step("Grew", fmt.Sprintf("the %s of %s", disk.name, id),
				fmt.Sprintf("%s to %s", humanSize(info.Size()), humanSize(want)))
		case want < info.Size():
			out.Warn(fmt.Sprintf("the %s of %s is %s, more than resources.%s (%s)", disk.name, id,
				humanSize(info.Size()), disk.key, humanSize(want)), disk.smaller)
		}
	}
	return nil
}

// humanSize writes a disk size in GB, or MB below one GB, as `caspian status`
// writes sizes.
func humanSize(n int64) string {
	switch {
	case n >= 1<<30 && n%(1<<30) == 0:
		return fmt.Sprintf("%d GB", n>>30)
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%d MB", n>>20)
}

// createDisk creates a blank sparse disk, which the guest formats on its
// first boot.
func createDisk(path string, size int64) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// start starts an existing instance's host process and waits until the guest has booted. With
// background, the instance starts in the background; otherwise a connection starts it, and it
// stops when its last connection closes. The caller holds the lock of the instance's starts.
func (m Manager) start(ctx context.Context, id ID, background bool) error {
	d := m.dirs(id)
	if _, running := Running(d); running {
		return fmt.Errorf("instance %s already runs", id)
	}
	record, err := ReadRecord(d)
	if err != nil {
		return err
	}
	ref, err := image.ParseRef(record.Image, id.Org)
	if err != nil {
		return err
	}
	info, err := (image.Store{Paths: m.Config.Paths}).Get(ref)
	if err != nil {
		return fmt.Errorf("instance %s uses image %s, which is gone (%w); recreate the instance", id, ref, err)
	}
	m.warnIfInputsChanged(ctx, ref, info)
	// A Ctrl-C while the build context was read starts nothing.
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := m.checkMounts(); err != nil {
		return err
	}
	if _, err := hostTimezone(m.Config.Timezone); err != nil {
		return err
	}
	if err := m.growDisks(id); err != nil {
		return err
	}
	// The memory is balanced and the instance recorded in one step; the host process takes
	// the record over once it runs, and boots the VM with what the balance gave it.
	manifest, err := selfupdate.Current()
	if err != nil {
		return err
	}
	sandbox := m.sandboxRecord(id)
	sandbox.Components = manifest.Versions(instanceComponents...)
	if _, err := scheduler.Reserve(ctx, m.Config.Paths.Run, d.Run, m.Config.Limits.Memory, sandbox, attach); err != nil {
		return memoryHelp(err)
	}
	if err := m.boot(ctx, id, background); err != nil {
		// A start that failed gives the memory it took back to the other sandboxes, unless
		// its host process still runs and holds it.
		if _, running := Running(d); !running {
			scheduler.Release(m.Config.Paths.Run, d.Run, m.Config.Limits.Memory, attach)
		}
		return err
	}
	out := ui.New(m.Out)
	// Running while connected is the usual case and needs no words; the background does.
	detail := fmt.Sprintf("%s · ssh `%s`", ref, SSHName(m.Config.Paths, id))
	if background {
		detail += " · in the background, until `caspian stop`"
	}
	out.Step("Started", id.String(), detail)
	s, _ := Running(d)
	for _, p := range s.Ports {
		out.Step("Forwarded", fmt.Sprintf("port %d", p.Guest), fmt.Sprintf("to 127.0.0.1:%d", p.Host))
	}
	for _, n := range s.Notices {
		out.Warn(n.Message)
	}
	return nil
}

// boot starts the host process of an instance whose memory is reserved, and waits until the
// guest has booted.
func (m Manager) boot(ctx context.Context, id ID, background bool) error {
	d := m.dirs(id)
	if err := writeJSON(filepath.Join(d.State, configFile), m.Config); err != nil {
		return err
	}
	if err := m.writeInstructions(id); err != nil {
		return err
	}
	if err := spawnHost(d, background); err != nil {
		return err
	}
	if err := waitUntilReady(ctx, d); err != nil {
		return err
	}
	if err := m.setUpSSH(); err != nil {
		return err
	}
	// The guest reported its host key, which `caspian ssh-known-hosts` gives ssh, so
	// `ssh <name>` checks it without asking.
	_, err := HostKey(m.Config.Paths, id)
	return err
}

// sandboxRecord is the instance as the memory balance records it: its name, this process, its
// minimum and its recommended memory.
func (m Manager) sandboxRecord(id ID) scheduler.Sandbox {
	return scheduler.Sandbox{Name: id.String(), PID: os.Getpid(), Memory: m.Config.Resources.Memory,
		MemoryMin: m.Config.Resources.MemoryMin}
}

// attach returns a running sandbox from its run folder, for the memory balance.
func attach(runDir string) vm.Sandbox {
	return (&cloudhypervisor.Backend{}).Attach(runDir)
}

// fillingLook is the time between the two looks at an instance that has more than it was
// given: a balloon that is filling takes hundreds of MB in it.
const fillingLook = 100 * time.Millisecond

// memoryNow returns the memory a running instance has now and what the balance gave it, from
// its hypervisor, and whether it holds more than it was given; zeros when the hypervisor does
// not answer. An instance also has more than it was given while its balloon is still filling,
// in the first seconds after a start or a balance. So memoryNow looks a second time at such an
// instance: one whose memory goes down is not holding more.
func memoryNow(d Dirs) (has, given int64, over bool) {
	sandbox := attach(d.Run)
	has, given, err := sandbox.Memory()
	if err != nil {
		return 0, 0, false
	}
	if !scheduler.Over(has, given) {
		return has, given, false
	}
	time.Sleep(fillingLook)
	again, _, err := sandbox.Memory()
	if err == nil && again < has {
		return again, given, false
	}
	return has, given, true
}

// guestStats asks a running instance's guest for a sample of its resources, for `caspian
// status`. It reports false for a guest that has not booted, that speaks another protocol
// version, or that does not answer.
func guestStats(d Dirs) (protocol.GuestStats, bool) {
	s, running := Running(d)
	if !running || !s.Ready || s.GuestProtocol != protocol.Version {
		return protocol.GuestStats{}, false
	}
	stats, err := scheduler.AskStats(attach(d.Run))
	return stats, err == nil
}

// setUpSSH writes Caspian's SSH configuration, with which `ssh <name>` reaches an instance and
// starts a stopped one.
func (m Manager) setUpSSH() error {
	caspian, err := os.Executable()
	if err != nil {
		return err
	}
	return ssh.WriteConfig(m.Home, caspian)
}

// DialSSH connects to the sshd of a running instance, for `caspian ssh-proxy`, which holds a
// connection to it ([Connect]).
func DialSSH(paths state.Paths, id ID) (net.Conn, error) {
	d := DirsOf(paths, id)
	if _, running := Running(d); !running {
		return nil, fmt.Errorf("%s is not running", id)
	}
	return (&cloudhypervisor.Backend{}).Attach(d.Run).Dial(protocol.PortSSH)
}

// checkMounts makes sure the host folder of every mount exists. Caspian never
// creates one by itself, so a typo never becomes a new folder: a missing
// folder is named, and created only with --create-mount-folders.
func (m Manager) checkMounts() error {
	if err := checkSharedLinks(m.Config.Paths, m.Config.Mounts); err != nil {
		return err
	}
	var missing []string
	for _, mount := range m.Config.Mounts {
		info, err := os.Stat(mount.Host)
		name := mount.Host
		if mount.Written != mount.Host {
			name = fmt.Sprintf("%s (%s)", mount.Written, mount.Host)
		}
		switch {
		case err == nil && !info.IsDir():
			return fmt.Errorf("%s is not a folder, so it cannot be shared", name)
		case err == nil:
			continue
		case !errors.Is(err, fs.ErrNotExist):
			return err
		case m.CreateMountFolders:
			if err := os.MkdirAll(mount.Host, 0o755); err != nil {
				return err
			}
			ui.New(m.Out).Step("Created", name, "mount folder")
		default:
			missing = append(missing, name+" is missing on the host.")
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return missingMountsError(missing)
}

// memoryHelp says how to make room when an instance does not fit in
// limits.memory.
func memoryHelp(err error) error {
	var full *scheduler.FullError
	if !errors.As(err, &full) {
		return err
	}
	return ui.WithHelp(err, "stop an instance to free its memory (`caspian stop <name>`), give this one a "+
		"smaller resources.memory_min, or raise limits.memory in ~/.caspian/host.yaml")
}

// isHostProcess reports whether pid is the host process of the instance in
// d: alive and started as `caspian internal-host <state> <run>` for it. A
// PID left in state.json by a host process that was killed may belong to
// another program by now, which Caspian must never signal.
func isHostProcess(pid int, d Dirs) bool {
	cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	args := strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")
	return len(args) == 4 && args[1] == HostCommand && args[2] == d.State && args[3] == d.Run
}

// HostCommand is the hidden command with which caspian runs as an
// instance's host process: caspian <HostCommand> <state folder> <run folder>.
const HostCommand = "internal-host"

// spawnHost starts the instance's host process, in its own session, so it outlives the command
// that started it; with background, for an instance that starts in the background.
func spawnHost(d Dirs, background bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d.Run, 0o700); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(d.Run, stateFile))
	_ = os.Remove(filepath.Join(d.Run, scheduler.LogFile))
	log, err := os.Create(filepath.Join(d.Run, hostLogFile))
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	cmd := exec.Command(exe, HostCommand, d.State, d.Run)
	cmd.Stdout, cmd.Stderr = log, log
	if background {
		cmd.Env = append(os.Environ(), backgroundEnv+"=1")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start the host process: %w", err)
	}
	// A host process that fails while this command still runs is reaped
	// here; otherwise it would stay a zombie, which still looks alive.
	go func() { _ = cmd.Wait() }()
	return nil
}

// waitUntilReady waits until the guest reports that it booted, and fails
// with the host process's log when it stops first. The host process stops an
// instance that does not boot in time and records why, so this waits for that
// stop too.
func waitUntilReady(ctx context.Context, d Dirs) error {
	deadline := time.Now().Add(bootTimeout + stopTimeout)
	seenRunning := false
	for time.Now().Before(deadline) {
		s, running := Running(d)
		if s.Ready && running {
			return nil
		}
		// A host process that failed before this loop saw it run has
		// recorded why.
		if !running && s.Error != "" {
			return errors.New(s.Error)
		}
		seenRunning = seenRunning || running
		if seenRunning && !running {
			return fmt.Errorf("the instance stopped while booting: %s\n%s", s.Error, logTail(d))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("the instance did not boot within %s; its logs are in %s\n%s", bootTimeout, d.Run, logTail(d))
}

// failedBootDir is the folder in an instance's run folder that keeps the logs of its last
// boot that failed. The next start writes new logs, and does not touch this folder.
const failedBootDir = "failed-boot"

// missingMountsError names the host folders of mounts that are missing.
type missingMountsError []string

// Error lists the folders and says which flag creates them, for a command that takes it.
func (e missingMountsError) Error() string { return e.with("Run with --create-mount-folders") }

// with lists the folders and ends with how to create them.
func (e missingMountsError) with(how string) string {
	them := "them"
	if len(e) == 1 {
		them = "it"
	}
	return strings.Join(e, "\n") + "\n" + how + " to create " + them + "."
}

// keepFailedBootTail is how much of each log of a boot that failed is kept: its end. The guest
// writes its console, without a limit.
const keepFailedBootTail = 1 << 20

// keepFailedBoot copies the logs of a boot that failed to the run folder's failed-boot folder,
// in place of an earlier failure's, and returns that folder. A log that is missing is left out.
func keepFailedBoot(d Dirs) string {
	kept := filepath.Join(d.Run, failedBootDir)
	_ = os.RemoveAll(kept)
	if err := os.MkdirAll(kept, 0o700); err != nil {
		return d.Run
	}
	for _, name := range []string{"console.log", "cloud-hypervisor.log", hostLogFile} {
		if data, err := readTail(filepath.Join(d.Run, name), keepFailedBootTail); err == nil {
			_ = os.WriteFile(filepath.Join(kept, name), data, 0o600)
		}
	}
	return kept
}

// readTail returns the end of a file, at most limit bytes.
func readTail(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err == nil && info.Size() > limit {
		if _, err := f.Seek(-limit, io.SeekEnd); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(io.LimitReader(f, limit))
}

// logTail returns the last lines of the host process's log.
func logTail(d Dirs) string {
	data, _ := os.ReadFile(filepath.Join(d.Run, hostLogFile))
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	return strings.Join(lines[max(len(lines)-10, 0):], "\n")
}

// Stop takes an instance out of the background. With no connection open, or with now, the
// instance stops at once: its host process powers the guest off cleanly, which closes the
// connections. Otherwise it stops when its last connection closes, and Stop says which
// connections it waits for. When ctx ends (Ctrl-C), Stop stops waiting; the host process still
// powers the guest off.
func (m Manager) Stop(ctx context.Context, id ID, now bool) error {
	d := m.dirs(id)
	if found, err := exists(d); err != nil || !found {
		return errors.Join(err, fmt.Errorf("there is no instance %s", id))
	}
	if _, running := Running(d); !running {
		return fmt.Errorf("instance %s is not running", id)
	}
	if !now {
		kinds, err := m.release(ctx, d)
		if err != nil {
			return err
		}
		if len(kinds) > 0 {
			out := ui.New(m.Out)
			closes := "close"
			if len(kinds) == 1 {
				closes = "closes"
			}
			out.Doing("Stopping", id.String(), fmt.Sprintf("when %s %s: %s", connectionsText(len(kinds)), closes,
				strings.Join(kinds, ", ")))
			out.Note(fmt.Sprintf("`caspian stop --now %s` closes them and stops it at once.", id.Name))
			return nil
		}
	}
	return m.stopNow(ctx, id)
}

// release takes a running instance out of the background and returns the connections that keep
// it running. A connection that just ended may still be closing, such as an ssh command's, so
// release asks a second time after a moment. A host process that does not answer has no
// connections to wait for.
func (m Manager) release(ctx context.Context, d Dirs) ([]string, error) {
	kinds, err := release(d)
	if err != nil || len(kinds) == 0 {
		return nil, nil //nolint:nilerr // the instance is stopped at once instead
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(closingWait):
	}
	kinds, err = release(d)
	if err != nil {
		return nil, nil //nolint:nilerr // likewise
	}
	return kinds, nil
}

// stopNow stops a running instance at once, and waits until its host process has ended.
func (m Manager) stopNow(ctx context.Context, id ID) error {
	d := m.dirs(id)
	if err := m.unmountAll(id); err != nil {
		return err
	}
	s, running := Running(d)
	if !running {
		// Its last connection closed in the meantime.
		ui.New(m.Out).Step("Stopped", id.String(), "")
		return nil
	}
	if err := syscall.Kill(s.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	deadline := time.Now().Add(stopTimeout)
	// Only this instance's host process is waited for and killed: once it
	// ends, its PID may be reused by another program.
	for isHostProcess(s.PID, d) && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	if isHostProcess(s.PID, d) {
		_ = syscall.Kill(s.PID, syscall.SIGKILL)
		// A killed host process balances nothing, so this command does.
		scheduler.Release(m.Config.Paths.Run, d.Run, m.Config.Limits.Memory, attach)
		return fmt.Errorf("instance %s did not stop within %s and was killed", id, stopTimeout)
	}
	ui.New(m.Out).Step("Stopped", id.String(), "")
	return nil
}

// stopIfRunning stops an instance that runs, at once, and reports whether it was in the
// background.
func (m Manager) stopIfRunning(ctx context.Context, id ID) (bool, error) {
	s, running := Running(m.dirs(id))
	if !running {
		return false, nil
	}
	return s.Background, m.stopNow(ctx, id)
}

// Delete stops an instance and deletes it with its disks; the image stays.
func (m Manager) Delete(ctx context.Context, id ID) error {
	d := m.dirs(id)
	if found, err := exists(d); err != nil || !found {
		return errors.Join(err, fmt.Errorf("there is no instance %s", id))
	}
	// No connection may start the instance while it is removed: a client that connects again
	// by itself, such as an editor, would start it between the stop and the removal.
	unlock, err := lockStart(ctx, d)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := m.stopIfRunning(ctx, id); err != nil {
		return err
	}
	if err := m.unmountAll(id); err != nil {
		return err
	}
	if err := os.RemoveAll(d.Run); err != nil {
		return err
	}
	if err := os.RemoveAll(d.State); err != nil {
		return err
	}
	ui.New(m.Out).Step("Removed", id.String(), "")
	return nil
}

// Restart starts an instance in the background, with the configuration and components of now,
// after it stopped it when it runs. A running instance with connections open is refused, unless
// now, which closes them.
func (m Manager) Restart(ctx context.Context, id ID, now bool) error {
	d := m.dirs(id)
	if found, err := exists(d); err != nil || !found {
		return errors.Join(err, fmt.Errorf("there is no instance %s", id))
	}
	if !now {
		kinds, err := openConnections(ctx, d)
		if err != nil {
			return err
		}
		if len(kinds) > 0 {
			return ui.WithHelp(fmt.Errorf("instance %s has %s open: %s", id, connectionsText(len(kinds)),
				strings.Join(kinds, ", ")),
				fmt.Sprintf("close them first, or let `caspian restart --now %s` close them", id.Name))
		}
	}
	unlock, err := lockStart(ctx, d)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := m.stopIfRunning(ctx, id); err != nil {
		return err
	}
	return m.start(ctx, id, true)
}

// openConnections returns the kinds of a running instance's open connections. As `caspian stop`
// does, it looks a second time after a moment when there are some: a connection that just ended
// may still be closing, such as an ssh command's.
func openConnections(ctx context.Context, d Dirs) ([]string, error) {
	s, running := Running(d)
	if !running || len(s.Connections) == 0 {
		return nil, nil
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(closingWait):
	}
	s, running = Running(d)
	if !running {
		return nil, nil
	}
	return s.Connections, nil
}

// Recreate moves an instance to the image version of caspian.yaml: it
// discards overlay.img and keeps work.img (/work, the home layer, the SSH host
// key). It stops a running instance at once, and starts it again when it was in the
// background; otherwise its next connection starts it.
func (m Manager) Recreate(ctx context.Context, id ID) error {
	d := m.dirs(id)
	record, err := ReadRecord(d)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("there is no instance %s", id)
	}
	if err != nil {
		return err
	}
	ref, err := m.ensureImage(ctx)
	if err != nil {
		return err
	}
	unlock, err := lockStart(ctx, d)
	if err != nil {
		return err
	}
	defer unlock()
	wasBackground, err := m.stopIfRunning(ctx, id)
	if err != nil {
		return err
	}
	if err := m.newOverlay(id, record, ref.String()); err != nil {
		return err
	}
	if wasBackground {
		return m.start(ctx, id, true)
	}
	return nil
}

// newOverlay gives an instance an empty overlay on an image version and
// records that version; /work and the home are on work.img and stay.
func (m Manager) newOverlay(id ID, record Record, image string) error {
	d := m.dirs(id)
	overlay := filepath.Join(d.State, overlayFile)
	if err := os.Remove(overlay); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := createDisk(overlay, m.diskSizes()[overlayFile]); err != nil {
		return err
	}
	record.Image = image
	if err := writeJSON(filepath.Join(d.State, recordFile), record); err != nil {
		return err
	}
	ui.New(m.Out).Step("Recreated", id.String(), "on "+image)
	return nil
}

// StopForRebuild prepares an instance whose image version is about to be
// replaced by a new build of it: it stops it at once and gives it a new, empty
// overlay, since the old one only fits the old build; /work and the home
// stay. The empty overlay fits either build, so an interruption at any point
// leaves the instance stopped but consistent. It reports whether the
// instance was in the background, which [Manager.AfterRebuild] starts again.
//
// It also takes the lock of the instance's starts and returns its release, which the caller
// calls once the build is over and [Manager.AfterRebuild] has run: no connection may start the
// instance on the old image while the version is replaced under it.
func (m Manager) StopForRebuild(ctx context.Context, id ID) (background bool, release func(), err error) {
	release, err = lockStart(ctx, m.dirs(id))
	if err != nil {
		return false, func() {}, err
	}
	if background, err = m.stopIfRunning(ctx, id); err != nil {
		return background, release, err
	}
	record, err := ReadRecord(m.dirs(id))
	if err != nil {
		return background, release, err
	}
	return background, release, m.newOverlay(id, record, record.Image)
}

// AfterRebuild starts again, in the background, an instance that was there before its image
// version was built again. An instance that ran only for its connections stays stopped: its
// next connection starts it.
func (m Manager) AfterRebuild(ctx context.Context, id ID, start bool) error {
	if !start {
		return nil
	}
	// A command that works without an instance's configuration (its file
	// gone or broken) has the project's; starting with it would give the
	// instance the project's network, mounts and tokens instead of its own.
	if m.Merged == nil || m.Merged.Instance != id.Name {
		return fmt.Errorf("stopped for the build and not started again, since its configuration did not load; "+
			"fix it, then run `caspian start %s`", id)
	}
	// The caller holds the lock of the instance's starts, from StopForRebuild.
	return m.start(ctx, id, true)
}
