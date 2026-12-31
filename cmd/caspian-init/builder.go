//go:build linux

// The guest's builder mode.
//
// The VM boots from the builder disk, receives the Containerfile and its build context over vsock,
// builds the image with Buildah as root, writes the image's root file system to the blank output
// disk and powers off, whether the build worked or not. The build's network goes through the
// same vsock path as an instance's.
//
// Key responsibilities:
//
//   - Root: the read-only builder disk with a tmpfs on top, and the org's build cache disk.
//   - Job: the build header, the org's base when the cache lacks it, and the context, unpacked
//     without letting a path leave its folder.
//   - Memory: answers the host what the builder occupies, for the memory balance.
//   - Image: builds it, checks the requirements Caspian relies on inside it
//     (scripts/requirements-check.sh), and writes its root file system to a disk sized to its
//     content; the log goes to the host.

package main

import (
	"archive/tar"
	"bufio"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"caspian/internal/protocol"
)

// Mount points and paths of the builder mode.
const (
	builderUpper  = "/mnt/upper"         // tmpfs: the builder's writable layer
	containers    = "var/lib/containers" // Buildah's storage, on the cache disk
	contextDir    = "/build/context"     // the received build context
	builtImageTag = "localhost/caspian-build:latest"
)

// bootBuilder runs the builder mode instead of the instance boot. The VM
// powers off when the build is over, whether it worked or not.
func bootBuilder() {
	result := build()
	if result != nil {
		logf("build failed: %v", result)
	}
	powerOff()
}

// build prepares the builder, receives the job and builds; it reports the
// outcome to the host on the job connection.
func build() error {
	if err := setFileLimit(); err != nil {
		return err
	}
	if err := mountEarly(); err != nil {
		return err
	}
	protectWorkingSet(workingSetFile)
	disks, err := findDisks("/sys/block")
	if err != nil {
		return err
	}
	for _, role := range []string{protocol.DiskBuilder, protocol.DiskCache, protocol.DiskOutput} {
		if disks[role] == "" {
			return fmt.Errorf("no %s disk found", role)
		}
	}
	if err := prepareBuilderRoot(disks); err != nil {
		return err
	}
	// Without Caspian's programs, a build that does not use them still works.
	logIfFailed("/opt/caspian", mountOpt(newRoot))
	if err := switchRoot(newRoot); err != nil {
		return err
	}
	if err := setHostName("", nil); err != nil {
		return err
	}
	if err := loopbackUp(); err != nil {
		return err
	}
	if err := setupNetwork(); err != nil {
		return err
	}
	go func() { logIfFailed("TCP network stub", serveTCPStub()) }()
	go func() { logIfFailed("DNS network stub", serveDNSStub()) }()
	go func() { logIfFailed("control channel", serveBuilderControl()) }()
	job, err := dialHost(protocol.PortBuild)
	if err != nil {
		return err
	}
	defer func() { _ = job.Close() }()
	err = runBuild(job, disks[protocol.DiskOutput])
	if err != nil {
		_, _ = fmt.Fprintf(job, "%s failed: %v\n", protocol.BuildResultPrefix, err)
		return err
	}
	_, _ = fmt.Fprintf(job, "%s ok\n", protocol.BuildResultPrefix)
	return nil
}

// serveBuilderControl answers the host on the builder's control channel, so that a running
// build gives the memory it does not use to a start beside it.
func serveBuilderControl() error {
	fd, err := listenVsock(protocol.PortControl)
	if err != nil {
		return err
	}
	return acceptVsock(fd, protocol.PortControl, handleBuilderControl)
}

// handleBuilderControl answers one command of the host. The builder answers only what it
// occupies (STATS): it takes no shell, no command and no power-off from the host.
func handleBuilderControl(conn *os.File) {
	defer func() { _ = conn.Close() }()
	command, err := protocol.ReadCommand(protocol.NewCommandReader(conn))
	if err != nil {
		logf("control channel: %v", err)
		return
	}
	if command != protocol.CommandStats {
		_, _ = conn.WriteString("ERROR unknown command\n")
		return
	}
	_ = json.NewEncoder(conn).Encode(stats())
}

// prepareBuilderRoot formats a new cache disk and assembles the builder's
// root: the read-only builder disk with a tmpfs on top, and the cache disk at
// /var/lib/containers.
func prepareBuilderRoot(disks map[string]string) error {
	if err := formatIfBlank(disks[protocol.DiskCache]); err != nil {
		return err
	}
	if err := mountDisk(disks[protocol.DiskBuilder], mountImage, unix.MS_RDONLY); err != nil {
		return err
	}
	if err := os.MkdirAll(builderUpper, 0o755); err != nil {
		return err
	}
	if err := unix.Mount("tmpfs", builderUpper, "tmpfs", 0, "mode=0755"); err != nil {
		return fmt.Errorf("tmpfs for the builder: %w", err)
	}
	if err := mountOverlayFS(mountImage, filepath.Join(builderUpper, "upper"),
		filepath.Join(builderUpper, "scratch"), newRoot); err != nil {
		return err
	}
	return mountDisk(disks[protocol.DiskCache], filepath.Join(newRoot, containers), 0)
}

// runBuild receives the build context, builds it and writes the image to the
// output disk, sending the log to the host on job.
func runBuild(job *os.File, outputDisk string) error {
	r := bufio.NewReader(job)
	header, err := protocol.ReadBuildHeader(r)
	if err != nil {
		return err
	}
	// Temporary files go to the cache disk, not to the builder's RAM.
	tmp := filepath.Join("/", containers, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return err
	}
	env := append(os.Environ(), "TMPDIR="+tmp)
	if header.BaseImage != "" {
		if err := ensureBase(job, r, env, header, tmp); err != nil {
			return fmt.Errorf("the base image: %w", err)
		}
	}
	if err := receiveContext(r, contextDir); err != nil {
		return fmt.Errorf("receive the build context: %w", err)
	}
	start := time.Now()
	// Build steps use the VM's network, where every connection still goes
	// through the vsock redirect and the build's network rules; the VM is
	// the boundary, so neither a container network nor container isolation
	// is needed.
	// --pull=missing: an image already in the cache, Caspian's base among
	// them, is used as it is, without asking a registry.
	args := []string{"build", "--layers", "--isolation", "chroot", "--network", "host", "--pull=missing"}
	volumes, err := optVolumes(optDir)
	if err != nil {
		return err
	}
	args = append(args, volumes...)
	// The project's tools with their options, as YAML, for `RUN caspian-guest
	// tools install`, such as "claude-code: {version: \"2.1.332\"}\n".
	// The host sends it only for a Containerfile that declares ARG CASPIAN_TOOLS:
	// buildah warns about an argument that a Containerfile does not declare.
	if header.Tools != "" {
		args = append(args, "--build-arg", protocol.ToolsArg+"="+header.Tools)
	}
	if header.NoCache {
		// Every step runs again, so packages come fresh; base images in the
		// cache are kept, as --pull=missing says.
		args = append(args, "--no-cache")
	}
	args = append(args, "-t", builtImageTag, "-f", filepath.Join(contextDir, header.Containerfile), contextDir)
	if err := runLogged(job, env, "buildah", args...); err != nil {
		return fmt.Errorf("buildah build: %w", err)
	}
	_, _ = fmt.Fprintf(job, "buildah build took %.1f s\n", time.Since(start).Seconds())
	if id, err := output(env, "buildah", "images", "--no-trunc", "--format", "{{.ID}}", builtImageTag); err == nil {
		_, _ = fmt.Fprintf(job, "%s %s\n", protocol.BuildImagePrefix, strings.TrimSpace(id))
	}
	container, err := output(env, "buildah", "from", "--pull=never", builtImageTag)
	if err != nil {
		return err
	}
	defer func() { _ = exec.Command("buildah", "rm", container).Run() }()
	if missing := missingRequirements(env, container); missing != "" {
		return fmt.Errorf("the image lacks what Caspian needs: %s", missing)
	}
	ids, err := output(env, "buildah", "run", "--isolation", "chroot", "--network", "host", container,
		"--", "/bin/sh", "-c", "id -u dev && id -g dev")
	if err != nil {
		return fmt.Errorf("read the dev user's uid and gid: %w", err)
	}
	if fields := strings.Fields(ids); len(fields) == 2 {
		_, _ = fmt.Fprintf(job, "%s %s %s\n", protocol.BuildDevPrefix, fields[0], fields[1])
	}
	root, err := output(env, "buildah", "mount", container)
	if err != nil {
		return err
	}
	size, err := diskSize(root)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(job, "writing the image (%d MB) to %s\n", size, outputDisk)
	start = time.Now()
	if err := runLogged(job, env, "/sbin/mke2fs", "-q", "-F", "-t", "ext4", "-d", root, outputDisk,
		fmt.Sprintf("%dM", size)); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(job, "writing the image took %.1f s\n", time.Since(start).Seconds())
	return nil
}

// maxBaseContext limits the base's folder the host sends: a Containerfile and a
// few scripts.
const maxBaseContext = 64 << 20

// ensureBase makes sure the build cache holds the org's base at the version
// the host names: when it does not, or for a build without the cache, the
// host sends the base's folder as a tar stream after its size, and the base
// is built from it, tagged with its name, which the project's FROM reads, and
// with its name and version, which the next build looks for.
func ensureBase(job *os.File, r *bufio.Reader, env []string, h protocol.BuildHeader, tmp string) error {
	name := "localhost/" + h.BaseImage
	versioned := name + "-" + h.BaseVersion
	if !h.NoCache && exec.Command("buildah", "inspect", "--type", "image", versioned).Run() == nil {
		// The project's FROM reads the name, which a build of another
		// version may have moved: it points at this version again.
		if err := runLogged(job, env, "buildah", "tag", versioned, name); err != nil {
			return err
		}
		_, err := fmt.Fprintln(job, protocol.BasePresent)
		return err
	}
	if _, err := fmt.Fprintln(job, protocol.BaseNeeded); err != nil {
		return err
	}
	line, err := r.ReadString('\n')
	if err != nil {
		return err
	}
	size, err := strconv.ParseInt(strings.TrimSpace(line), 10, 64)
	if err != nil || size <= 0 || size > maxBaseContext {
		return fmt.Errorf("unexpected size of the base's folder %q", line)
	}
	dir := filepath.Join(tmp, "base-context")
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	stream := io.LimitReader(r, size)
	if err := receiveContext(stream, dir); err != nil {
		return err
	}
	// The rest of the stream, such as a tar's padding, is the base's too.
	if _, err := io.Copy(io.Discard, stream); err != nil {
		return err
	}
	args := []string{"build", "--layers", "--isolation", "chroot", "--network", "host"}
	volumes, err := optVolumes(optDir)
	if err != nil {
		return err
	}
	args = append(args, volumes...)
	if h.NoCache {
		// Fresh packages: every step again, and the base's own FROM image
		// pulled again if the registry has a newer one.
		args = append(args, "--no-cache", "--pull=newer")
	} else {
		args = append(args, "--pull=missing")
	}
	args = append(args, "-t", versioned, "-t", name,
		"-f", filepath.Join(dir, "Containerfile"), dir)
	return runLogged(job, env, "buildah", args...)
}

// requirementsCheck is the script that checks, inside the built image, what
// Caspian relies on. It prints what is missing, separated by "; ".
//
//go:embed scripts/requirements-check.sh
var requirementsCheck string

// missingRequirements runs the requirements check in the built image and
// returns what is missing, or "". An image without /bin/sh cannot run it.
func missingRequirements(env []string, container string) string {
	cmd := exec.Command("buildah", "run", "--isolation", "chroot", "--network", "host", container,
		"--", "/bin/sh", "-c", requirementsCheck)
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return "/bin/sh, which runs the requirements check"
	}
	return strings.TrimSpace(string(out))
}

// diskSize returns the size in MB of a disk for a root file system: its
// content plus a fifth and 64 MB for the file system itself. The image is
// read-only, so it needs no free space.
func diskSize(root string) (int64, error) {
	out, err := output(nil, "du", "-s", "-m", "-x", root)
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(out)
	if len(fields) == 0 {
		return 0, fmt.Errorf("du printed nothing for %s", root)
	}
	used, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return 0, err
	}
	return used*12/10 + 64, nil
}

// receiveContext unpacks the tar stream the host sends, up to its end, into
// dir. Paths that would leave dir are refused.
func receiveContext(r io.Reader, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	archive := tar.NewReader(bufio.NewReader(r))
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Join(dir, header.Name)
		if !strings.HasPrefix(target, filepath.Clean(dir)+string(os.PathSeparator)) {
			return fmt.Errorf("%q leaves the build context", header.Name)
		}
		switch header.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(target, 0o755)
		case tar.TypeReg:
			err = writeContextFile(target, archive, os.FileMode(header.Mode)&0o777)
		default:
			continue // links and devices have no place in a build context
		}
		if err != nil {
			return err
		}
	}
}

// writeContextFile writes one regular file of the build context.
func writeContextFile(path string, r io.Reader, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// runLogged runs a program with its output sent to the host.
func runLogged(log io.Writer, env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = log, log
	return cmd.Run()
}

// output runs a program and returns its trimmed standard output.
func output(env []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// logIfFailed prints a service's error on the console.
func logIfFailed(name string, err error) {
	if err != nil {
		logf("%s stopped: %v", name, err)
	}
}
