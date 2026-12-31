//go:build linux

// Command caspian-init is the program that runs inside the VM as /init.
//
// As process 1 it prepares the disks, switches into the project's root file system and keeps
// serving the VM, or runs the builder mode when the kernel command line asks for it; run as any
// other process it only reports its version.
//
// Key responsibilities:
//
//   - Process 1: sets PATH, which the kernel does not give process 1, then boots in builder mode
//     or as an instance.
//   - Mode: reads the kernel command line through a temporary mount of /proc, as nothing is
//     mounted yet.
//   - Other processes: --version prints the version, set at build time to match the caspian
//     binary's; anything else prints the usage and exits with 2.
package main

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// version is the release version, set at build time with
// -ldflags "-X main.version=<version>". It always matches the caspian binary.
var version = "dev"

func main() {
	if os.Getpid() == 1 {
		// The kernel starts process 1 without PATH; the programs it runs
		// (buildah, its helpers) need one.
		_ = os.Setenv("PATH", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
		if builderMode() {
			bootBuilder()
		}
		boot()
		return
	}
	os.Exit(run(os.Args[1:], os.Stdout))
}

// run executes the command line in args, writes its output to stdout and
// returns the process exit code.
func run(args []string, stdout io.Writer) int {
	if len(args) == 1 && args[0] == "--version" {
		_, _ = fmt.Fprintln(stdout, "caspian-init", version)
		return 0
	}
	_, _ = fmt.Fprintln(stdout, "Usage: caspian-init --version")
	return 2
}

// builderMode reports whether the kernel command line asks for the builder VM.
// It reads /proc/cmdline through a temporary mount of /proc, because nothing
// is mounted yet when process 1 starts.
func builderMode() bool {
	if err := os.MkdirAll("/proc", 0o755); err != nil {
		return false
	}
	if err := unix.Mount("proc", "/proc", "proc", 0, ""); err != nil {
		return false
	}
	mode, err := readMode("/proc/cmdline")
	_ = unix.Unmount("/proc", 0)
	return err == nil && mode == "builder"
}
