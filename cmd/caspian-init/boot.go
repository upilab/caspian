//go:build linux

// The guest's boot sequence as process 1.
//
// A failed boot powers the VM off after printing the error on the console, so a broken boot never
// looks like a running VM.
//
// Key responsibilities:
//
//   - Early system: the kernel file systems and the standard /dev links devtmpfs leaves out.
//   - Root file system: formats new disks, mounts the project image with its overlay, /work and
//     the home layer from the work disk, and the shared folders, then switches into it.
//   - System: the host name, /etc/hostname and /etc/hosts with the names for machines, loopback, the
//     network and the host's configuration; then the boot hooks, sshd and the ready report.
//   - Power off: flushes the disks and turns the VM off.

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"caspian/internal/notices"
	"caspian/internal/protocol"
)

// Mount points inside the initramfs, before the switch into the new root.
const (
	mountImage   = "/mnt/image"   // the read-only project image
	mountOverlay = "/mnt/overlay" // overlay.img: the instance's changes outside the home
	mountWork    = "/mnt/work"    // work.img: the code (work/) and the home layer (home/dev/)
	newRoot      = "/mnt/root"    // the root file system the guest switches into
)

// devUser is the user whose home gets the persistent layer and who receives
// Caspian's SSH key.
const devUser = "dev"

// boot runs the boot sequence. If it fails, the VM powers off after the error
// is printed on the console, so a broken boot never looks like a running VM.
func boot() {
	logf("caspian-init %s starting", version)
	items, err := setup()
	if err != nil {
		logf("boot failed: %v", err)
		powerOff()
	}
	// The host hears that the guest is ready once the guest takes connections: a shell or an
	// SSH session that started the instance connects at that moment.
	serve(func() { reportReady(items) })
}

// setup prepares the disks, the root file system and the network, and starts
// sshd. It returns the notices of the boot, for the ready message.
func setup() ([]notices.Notice, error) {
	if err := setFileLimit(); err != nil {
		return nil, err
	}
	if err := mountEarly(); err != nil {
		return nil, err
	}
	protectWorkingSet(workingSetFile)
	// The host process sends the configuration before anything else needs it.
	config, err := fetchConfig()
	if err != nil {
		return nil, err
	}
	disks, err := findDisks("/sys/block")
	if err != nil {
		return nil, err
	}
	if err := prepareRoot(disks); err != nil {
		return nil, err
	}
	// Without its swap the VM still boots: its kernel kills a program sooner.
	if device := disks[protocol.DiskSwap]; device != "" {
		logIfFailed("the swap", startSwap(device))
	}
	if err := mountShares(config.Shares); err != nil {
		return nil, err
	}
	// Without Caspian's programs the VM still boots, so the developer can get in.
	logIfFailed("/opt/caspian", mountOpt(newRoot))
	if err := switchRoot(newRoot); err != nil {
		return nil, err
	}
	logIfFailed("/opt/caspian's links", linkOpt(optBin, localBin))
	if err := setHostName(config.Hostname, config.Hosts); err != nil {
		return nil, err
	}
	noticeStore := notices.Store{Path: notices.File}
	var bootNotices []notices.Notice
	if msg, err := applyTimezone(config.Timezone); err != nil || msg != "" {
		if msg != "" {
			logf("%s", msg)
			item := notices.Notice{
				Key:       "timezone",
				Severity:  notices.SeverityWarning,
				Message:   msg,
				Timestamp: time.Now().UTC().Truncate(time.Second),
			}
			bootNotices = append(bootNotices, item)
			if err := noticeStore.Set(item); err != nil {
				logf("boot notices: %v", err)
			}
		}
		if err != nil {
			logf("time zone: %v", err)
		}
	}
	// Before Caspian's own network, so no setting of the image can undo it.
	applySysctl()
	if err := makeRuntimeDir(); err != nil {
		return nil, err
	}
	if err := loopbackUp(); err != nil {
		return nil, err
	}
	if err := setupNetwork(); err != nil {
		return nil, err
	}
	if err := applyHostConfig(config); err != nil {
		return nil, err
	}
	if err := writeConfigFile(caspianEtc, config.ConfigYAML); err != nil {
		return nil, err
	}
	if err := writeAgentInstructions(config.AgentsMD); err != nil {
		return nil, err
	}
	// The image's hooks, once everything above is in place and before anyone
	// can log in.
	runBootHooks(bootHooks)
	if err := startSSH(config.SSHKey); err != nil {
		return nil, err
	}
	go trimLoop()
	return bootNotices, nil
}

// mountEarly mounts the kernel file systems the boot sequence needs, and those
// every Linux system has, which systemd mounts elsewhere. They move into the
// root file system with /dev, /sys and /run.
func mountEarly() error {
	const nosuid, nodev, noexec = unix.MS_NOSUID, unix.MS_NODEV, unix.MS_NOEXEC
	mounts := []struct {
		source, target, fstype, data string
		flags                        uintptr
	}{
		{"devtmpfs", "/dev", "devtmpfs", "", nosuid},
		// The pseudo-terminals of `caspian shell` and SSH.
		{"devpts", "/dev/pts", "devpts", "ptmxmode=0666,mode=0620,gid=5", nosuid},
		// POSIX shared memory and message queues: Python's multiprocessing
		// locks (BitBake), PostgreSQL and Chromium need /dev/shm.
		{"tmpfs", "/dev/shm", "tmpfs", "mode=1777", nosuid | nodev},
		{"mqueue", "/dev/mqueue", "mqueue", "", nosuid | nodev | noexec},
		{"proc", "/proc", "proc", "", nosuid},
		{"sysfs", "/sys", "sysfs", "", nosuid},
		// cgroup v2, for containers (podman, Docker) and the tools that read
		// their limits.
		{"cgroup2", "/sys/fs/cgroup", "cgroup2", "", nosuid | nodev | noexec},
		{"tmpfs", "/run", "tmpfs", "mode=0755", nosuid},
	}
	for _, m := range mounts {
		if err := os.MkdirAll(m.target, 0o755); err != nil {
			return err
		}
		if err := unix.Mount(m.source, m.target, m.fstype, m.flags, m.data); err != nil {
			return fmt.Errorf("mount %s: %w", m.target, err)
		}
	}
	if err := makeRunLock(); err != nil {
		return err
	}
	if err := openDevices(); err != nil {
		return err
	}
	return linkStdDevices()
}

// linkStdDevices creates the standard links that devtmpfs does not: /dev/fd
// and /dev/stdin, /dev/stdout and /dev/stderr. Bash's process substitution
// (<(command)) and many scripts rely on them.
func linkStdDevices() error {
	links := map[string]string{
		"/dev/fd":     "/proc/self/fd",
		"/dev/stdin":  "/proc/self/fd/0",
		"/dev/stdout": "/proc/self/fd/1",
		"/dev/stderr": "/proc/self/fd/2",
	}
	for name, target := range links {
		if err := os.Symlink(target, name); err != nil && !os.IsExist(err) {
			return fmt.Errorf("link %s: %w", name, err)
		}
	}
	return nil
}

// prepareRoot formats new disks and assembles the root file system under
// newRoot: the image with overlay.img on top, work/ at /work and home/dev/ as
// the layer over the image's /home/dev.
func prepareRoot(disks map[string]string) error {
	for _, role := range []string{protocol.DiskImage, protocol.DiskOverlay, protocol.DiskWork} {
		if disks[role] == "" {
			return fmt.Errorf("no %s disk found", role)
		}
	}
	for _, role := range []string{protocol.DiskOverlay, protocol.DiskWork} {
		if err := formatIfBlank(disks[role]); err != nil {
			return err
		}
	}
	if err := mountDisk(disks[protocol.DiskImage], mountImage, unix.MS_RDONLY); err != nil {
		return err
	}
	// The overlay and work disks grow with their settings, and give the space
	// their files free back to the host.
	for _, disk := range []struct{ role, dir string }{
		{protocol.DiskOverlay, mountOverlay}, {protocol.DiskWork, mountWork},
	} {
		if err := mountDisk(disks[disk.role], disk.dir, 0); err != nil {
			return err
		}
		// A disk that cannot grow still boots, at its old size: better than
		// an instance whose /work cannot be reached.
		if err := growFS(disks[disk.role], disk.dir); err != nil {
			logf("%v; it keeps its size", err)
		}
		if err := keepForTrim(disk.dir); err != nil {
			return err
		}
	}
	// The work disk holds the user's work: a later Caspian's layout is not
	// misread.
	if err := checkWorkLayout(mountWork); err != nil {
		return err
	}
	if err := mountOverlayFS(mountImage, filepath.Join(mountOverlay, "upper"),
		filepath.Join(mountOverlay, "scratch"), newRoot); err != nil {
		return err
	}
	uid, gid, err := lookupUser(filepath.Join(newRoot, "etc/passwd"), devUser)
	if err != nil {
		return err
	}
	return mountWorkDisk(uid, gid)
}

// mountWorkDisk mounts the work disk's work/ folder at /work, its home/dev/
// folder as the layer over the image's /home/dev, both owned by the dev user,
// and its etc/caspian/ssh/ folder, which keeps the SSH host key, at
// /etc/caspian/ssh. The folders mirror where they appear in the VM.
func mountWorkDisk(uid, gid int) error {
	if err := bindDir(filepath.Join(mountWork, hostKeyDir), filepath.Join(newRoot, hostKeyDir), 0o700); err != nil {
		return err
	}
	code := filepath.Join(mountWork, "work")
	homeUpper := filepath.Join(mountWork, "home", devUser)
	for _, dir := range []string{code, homeUpper} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.Chown(dir, uid, gid); err != nil {
			return err
		}
	}
	workTarget := filepath.Join(newRoot, "work")
	if err := os.MkdirAll(workTarget, 0o755); err != nil {
		return err
	}
	if err := unix.Mount(code, workTarget, "", unix.MS_BIND, ""); err != nil {
		return fmt.Errorf("bind /work: %w", err)
	}
	homeLower := filepath.Join(mountImage, "home", devUser)
	return mountOverlayFS(homeLower, homeUpper, filepath.Join(mountWork, "home-scratch"),
		filepath.Join(newRoot, "home", devUser))
}

// bindDir creates source and target with mode and mounts source at target.
func bindDir(source, target string, mode os.FileMode) error {
	for _, dir := range []string{source, target} {
		if err := os.MkdirAll(dir, mode); err != nil {
			return err
		}
	}
	if err := unix.Mount(source, target, "", unix.MS_BIND, ""); err != nil {
		return fmt.Errorf("bind %s: %w", target, err)
	}
	return nil
}

// mountDisk mounts an ext4 disk at target with the given flags.
func mountDisk(device, target string, flags uintptr) error {
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	if err := unix.Mount(device, target, "ext4", flags, ""); err != nil {
		return fmt.Errorf("mount %s at %s: %w", device, target, err)
	}
	return nil
}

// mountOverlayFS mounts lower with upper on top at target; scratch is the
// empty folder overlayfs needs on the same file system as upper.
func mountOverlayFS(lower, upper, scratch, target string) error {
	for _, dir := range []string{upper, scratch, target} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	options := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s", lower, upper, scratch)
	if err := unix.Mount("overlay", target, "overlay", 0, options); err != nil {
		return fmt.Errorf("overlay at %s: %w", target, err)
	}
	return nil
}

// mountShares mounts each shared folder over virtiofs inside the new root.
func mountShares(shares []protocol.Share) error {
	for _, s := range shares {
		target := filepath.Join(newRoot, s.Path)
		if err := os.MkdirAll(target, 0o755); err != nil {
			return err
		}
		if err := unix.Mount(s.Tag, target, "virtiofs", 0, ""); err != nil {
			return fmt.Errorf("virtiofs %s at %s: %w", s.Tag, s.Path, err)
		}
	}
	return nil
}

// switchRoot moves the kernel file systems into root and makes it the root
// file system of this process, like switch_root(8). The initramfs files stay
// in memory; they are a few megabytes.
func switchRoot(root string) error {
	for _, dir := range []string{"/dev", "/proc", "/sys", "/run"} {
		target := filepath.Join(root, dir)
		if err := os.MkdirAll(target, 0o755); err != nil {
			return err
		}
		if err := unix.Mount(dir, target, "", unix.MS_MOVE, ""); err != nil {
			return fmt.Errorf("move %s: %w", dir, err)
		}
	}
	if err := unix.Chdir(root); err != nil {
		return err
	}
	if err := unix.Mount(".", "/", "", unix.MS_MOVE, ""); err != nil {
		return fmt.Errorf("move new root: %w", err)
	}
	if err := unix.Chroot("."); err != nil {
		return fmt.Errorf("chroot: %w", err)
	}
	return unix.Chdir("/")
}

// defaultHostName is the VM's host name when the host names none: the
// builder's.
const defaultHostName = "caspian"

// setHostName sets the host name and writes /etc/hostname and /etc/hosts.
// The image's /etc/hostname would name another machine. Images built from a
// Containerfile have an empty /etc/hosts, because Docker and Podman write it when
// a container starts; Caspian takes their place, so without this file
// localhost would not resolve.
func setHostName(name string, hosts []protocol.Host) error {
	if name == "" {
		name = defaultHostName
	}
	if err := unix.Sethostname([]byte(name)); err != nil {
		return fmt.Errorf("set hostname: %w", err)
	}
	if err := os.WriteFile("/etc/hostname", []byte(name+"\n"), 0o644); err != nil {
		return fmt.Errorf("write /etc/hostname: %w", err)
	}
	if err := os.WriteFile("/etc/hosts", []byte(hostsFile(name, hosts)), 0o644); err != nil {
		return fmt.Errorf("write /etc/hosts: %w", err)
	}
	return nil
}

// hostsFile returns the content of /etc/hosts: localhost, the VM's own name,
// then the names for machines, one line each.
func hostsFile(name string, hosts []protocol.Host) string {
	var b strings.Builder
	b.WriteString("127.0.0.1 localhost\n127.0.1.1 " + name + "\n")
	for _, h := range hosts {
		b.WriteString(h.Address + " " + h.Name + "\n")
	}
	return b.String()
}

// loopbackUp brings up the loopback interface, which sshd and the vsock
// forwarding use.
func loopbackUp() error {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	ifr, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	if err := unix.IoctlIfreq(fd, unix.SIOCGIFFLAGS, ifr); err != nil {
		return fmt.Errorf("read loopback flags: %w", err)
	}
	ifr.SetUint16(ifr.Uint16() | unix.IFF_UP)
	if err := unix.IoctlIfreq(fd, unix.SIOCSIFFLAGS, ifr); err != nil {
		return fmt.Errorf("bring loopback up: %w", err)
	}
	return nil
}

// powerOff flushes the disks and turns the VM off.
func powerOff() {
	unix.Sync()
	time.Sleep(time.Second)
	_ = unix.Reboot(unix.LINUX_REBOOT_CMD_POWER_OFF)
	select {}
}

// logf prints a message on the VM's console.
func logf(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, "caspian-init: "+format+"\n", args...)
}
