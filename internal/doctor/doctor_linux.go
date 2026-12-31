//go:build linux

// The checks of the host that need Linux: KVM, the kernel and virtiofsd.
//
// virtiofsd is checked by starting it on an empty folder, as this user, and waiting for its
// socket: on Ubuntu, AppArmor allows its namespaces only to the distribution's package.
//
// Key responsibilities:
//
//   - KVM: checks that the user can open /dev/kvm; a failure says how to enable KVM or join its
//     group.
//   - Kernel: reports the host kernel's version.
//   - virtiofsd: finds the distribution's virtiofsd and its version ([VirtiofsdVersion]), and
//     checks that it can sandbox itself; a failure gives its last line of output.

package doctor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"caspian/internal/vm/cloudhypervisor"
)

// checkKVM checks that the user can open /dev/kvm.
func checkKVM() Finding {
	f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if err == nil {
		_ = f.Close()
		return Finding{OK, "KVM", "/dev/kvm is usable"}
	}
	if os.IsNotExist(err) {
		return Finding{Failure, "KVM", "/dev/kvm does not exist: enable virtualization in the firmware " +
			"(or nested virtualization for a VM) and load the kvm module"}
	}
	return Finding{Failure, "KVM", "cannot open /dev/kvm (" + err.Error() + "); add yourself to its group " +
		"with `sudo usermod -aG kvm $USER`, then log in again"}
}

// checkHostKernel reports the host kernel's version.
func checkHostKernel() Finding {
	var name unix.Utsname
	if err := unix.Uname(&name); err != nil {
		return Finding{Warning, "host kernel", err.Error()}
	}
	return Finding{OK, "host kernel", "Linux " + unix.ByteSliceToString(name.Release[:])}
}

// VirtiofsdVersion returns the version and path of the distribution's
// virtiofsd, or "" for each it cannot find.
func VirtiofsdVersion() (version, path string) {
	path = cloudhypervisor.FindVirtiofsd()
	if path == "" {
		return "", ""
	}
	out, err := exec.Command(path, "--version").Output()
	if err != nil {
		return "", path
	}
	return strings.TrimPrefix(strings.TrimSpace(string(out)), "virtiofsd "), path
}

// checkVirtiofsd checks that virtiofsd is installed and can sandbox itself as
// this user: it starts it on an empty folder and waits for its socket. On
// Ubuntu, AppArmor allows the namespaces only to the distribution's package.
func checkVirtiofsd() Finding {
	path := cloudhypervisor.FindVirtiofsd()
	if path == "" {
		return Finding{Failure, "virtiofsd", "not installed; shared folders need it: `sudo apt install virtiofsd`"}
	}
	version := path
	if v, _ := VirtiofsdVersion(); v != "" {
		version = "virtiofsd " + v + " (" + path + ")"
	}
	dir, err := os.MkdirTemp("", "caspian-doctor-")
	if err != nil {
		return Finding{Warning, "virtiofsd", version + "; cannot test its sandbox: " + err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	socket := filepath.Join(dir, "virtiofs.sock")
	share := filepath.Join(dir, "share")
	if err := os.Mkdir(share, 0o700); err != nil {
		return Finding{Warning, "virtiofsd", version + "; cannot test its sandbox: " + err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--socket-path="+socket, "--shared-dir="+share)
	var output strings.Builder
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		return Finding{Failure, "virtiofsd", version + " does not start: " + err.Error()}
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	for {
		if _, err := os.Stat(socket); err == nil {
			cancel()
			<-exited
			return Finding{OK, "virtiofsd", version + ", sandbox works"}
		}
		select {
		case <-exited:
			return Finding{Failure, "virtiofsd", version + " cannot sandbox itself as this user: " +
				lastLine(output.String()) + "; use the distribution's package, whose AppArmor profile allows it"}
		case <-ctx.Done():
			<-exited
			return Finding{Failure, "virtiofsd", version + " did not create its socket in 5 seconds"}
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// lastLine returns the last non-empty line of a program's output.
func lastLine(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
