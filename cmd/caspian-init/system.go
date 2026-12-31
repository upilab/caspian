//go:build linux

// The parts of a standard Linux system that systemd and udev set up elsewhere.
//
// A container runtime sets them up in Docker; here the guest does it at every boot.
//
// Key responsibilities:
//
//   - Folders: /run/lock, and dev's runtime folder /run/user/<uid>.
//   - Devices: FUSE and TUN, open to every user.
//   - Limits: an open-file limit of 4,096 that a process may raise to 524,288.
//   - sysctl: the image's /etc/sysctl.d and /usr/lib/sysctl.d settings.
//   - Memory: the kernel's protection of a VM that runs out of memory.

package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// fileLimit is the open-file limit of every process in the VM. The soft limit
// stays at the 4,096 the VM had before; the hard limit is systemd's, so a
// program that needs more files (BitBake, language servers, databases) can
// raise its own limit, which the kernel's default of 4,096 prevented.
var fileLimit = syscall.Rlimit{Cur: 4096, Max: 524288}

// setFileLimit sets fileLimit on process 1, which every process inherits. It
// uses the syscall package so that os/exec passes the new limit on, instead of
// the one the process started with.
func setFileLimit() error {
	limit := fileLimit
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return fmt.Errorf("set the open-file limit: %w", err)
	}
	return nil
}

// makeRunLock creates /run/lock, where /var/lock points in Ubuntu and Debian,
// writable by every user like /tmp.
func makeRunLock() error {
	if err := os.MkdirAll("/run/lock", 0o755); err != nil {
		return err
	}
	return os.Chmod("/run/lock", 0o777|os.ModeSticky)
}

// openDevices lets every user open the devices udev opens to them on other
// systems: FUSE, for sshfs, rclone mount and AppImages, and TUN, for rootless
// podman's network. devtmpfs creates both for root only.
func openDevices() error {
	for _, dev := range []string{"/dev/fuse", "/dev/net/tun"} {
		if err := os.Chmod(dev, 0o666); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// workingSetFile is where the kernel reads for how long it must be able to keep the pages in
// use in memory, in milliseconds, and workingSetTime is that time. A VM that runs out of memory
// drops the code of its programs and reads it from the disk again, and then answers nothing for
// minutes while its kernel still finds pages to drop. With this time set, the kernel does not
// wait: once it cannot keep the pages of the last second, it does what it does when memory is
// out, which is to take memory back from the balloon, or to kill the largest program when the
// balloon is empty.
const (
	workingSetFile = "/sys/kernel/mm/lru_gen/min_ttl_ms"
	workingSetTime = 1000
)

// protectWorkingSet writes workingSetTime to the kernel's file. A kernel without the file is
// older than this protection: the boot goes on, and the console log says so.
func protectWorkingSet(file string) {
	if err := os.WriteFile(file, []byte(strconv.Itoa(workingSetTime)), 0o644); err != nil {
		logf("this kernel does not protect a VM that runs out of memory: %v", err)
	}
}

// sysctlPath is procps' sysctl in the image.
const sysctlPath = "/usr/sbin/sysctl"

// applySysctl applies the image's /etc/sysctl.d and /usr/lib/sysctl.d, as
// systemd does at boot elsewhere; Ubuntu sets vm.max_map_count to 1048576
// there, for JVMs and Elasticsearch. Settings this kernel lacks, such as
// IPv6's, are skipped. An image without sysctl, or a setting that fails, never
// stops the boot: the error goes to the console log.
func applySysctl() {
	if _, err := os.Stat(sysctlPath); err != nil {
		return
	}
	cmd := exec.Command(sysctlPath, "--quiet", "--ignore", "--system")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		logf("sysctl --system: %v", err)
	}
}

// runtimeDir is dev's XDG_RUNTIME_DIR, which systemd-logind creates elsewhere
// for gpg-agent's, podman's and dbus's sockets.
func runtimeDir(uid int) string { return fmt.Sprintf("/run/user/%d", uid) }

// makeRuntimeDir creates dev's runtime folder, readable by dev alone.
func makeRuntimeDir() error {
	uid, gid, err := lookupUser("/etc/passwd", devUser)
	if err != nil {
		return err
	}
	// /run/user is open to every user; each folder in it to its user alone.
	if err := os.MkdirAll("/run/user", 0o755); err != nil {
		return err
	}
	dir := runtimeDir(uid)
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	return os.Chown(dir, uid, gid)
}
