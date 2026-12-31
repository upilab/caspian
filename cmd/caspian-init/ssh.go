//go:build linux

// SSH inside the VM, reached from the host over vsock.
//
// The image's sshd serves the dev user with Caspian's key.
//
// Key responsibilities:
//
//   - Keys: Caspian's key for dev, and the instance's host key, made on the first boot on the
//     work disk so it survives `caspian recreate`.
//   - sshd: started with that key; each vsock connection on the SSH port goes to it on loopback.
//   - Login: interactive logins start in /work, with a terminal type the image describes
//     (scripts/caspian-work.sh).
//   - Ready: tells the host that the guest is up, with the host key's public half.

package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"caspian/internal/notices"
	"caspian/internal/protocol"
)

// hostKeyDir holds the instance's SSH host key, relative to the root. It lives
// on work.img, so the key survives `caspian recreate`.
const hostKeyDir = "etc/caspian/ssh"

// hostKey is the instance's SSH host key inside the VM.
const hostKey = "/" + hostKeyDir + "/ssh_host_ed25519_key"

// loginProfile moves an interactive SSH login from the home to /work, and
// replaces a terminal type the image does not describe; the login shell reads
// it through /etc/profile. Commands sent over SSH are not interactive and keep
// starting in the home.
const loginProfile = "/etc/profile.d/caspian-work.sh"

// loginScript is the content of loginProfile.
//
//go:embed scripts/caspian-work.sh
var loginScript string

// startSSH installs key for the dev user, creates the host key on the first
// boot and starts the image's sshd with it.
func startSSH(key string) error {
	if key == "" {
		return fmt.Errorf("the host's configuration has no SSH key")
	}
	uid, gid, err := lookupUser("/etc/passwd", devUser)
	if err != nil {
		return err
	}
	sshDir := filepath.Join("/home", devUser, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		return err
	}
	keys := filepath.Join(sshDir, "authorized_keys")
	if err := os.WriteFile(keys, []byte(key+"\n"), 0o600); err != nil {
		return err
	}
	for _, path := range []string{sshDir, keys} {
		if err := os.Chown(path, uid, gid); err != nil {
			return err
		}
	}
	// The host key is generated on the first boot and kept on work.img.
	if _, err := os.Stat(hostKey); os.IsNotExist(err) {
		logf("generating the SSH host key")
		if err := runCommand("/usr/bin/ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "", "-f", hostKey); err != nil {
			return err
		}
	}
	if err := os.MkdirAll("/run/sshd", 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(loginProfile, []byte(loginScript), 0o644); err != nil {
		return err
	}
	// The developer's SSH agent, X display and Unix sockets never reach the
	// VM, whatever the client asks (ssh -A, -X, -R with a socket); TCP
	// forwarding stays, for VS Code's ports.
	// SSH sessions get dev's runtime folder, as systemd-logind gives them
	// elsewhere; sudo leaves it out of root's environment.
	sshd := exec.Command("/usr/sbin/sshd", "-D", "-e", "-h", hostKey, "-o", "AllowAgentForwarding=no",
		"-o", "X11Forwarding=no", "-o", "AllowStreamLocalForwarding=no",
		"-o", "SetEnv=XDG_RUNTIME_DIR="+runtimeDir(uid))
	sshd.Stdout, sshd.Stderr = os.Stderr, os.Stderr
	if err := sshd.Start(); err != nil {
		return fmt.Errorf("start sshd: %w", err)
	}
	logf("sshd started (pid %d)", sshd.Process.Pid)
	return nil
}

// listenVsock listens on a vsock port of the guest, and returns the socket for [acceptVsock].
func listenVsock(port uint32) (int, error) {
	fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("vsock socket: %w", err)
	}
	if err := unix.Bind(fd, &unix.SockaddrVM{CID: unix.VMADDR_CID_ANY, Port: port}); err != nil {
		_ = unix.Close(fd)
		return -1, fmt.Errorf("vsock bind %d: %w", port, err)
	}
	if err := unix.Listen(fd, 16); err != nil {
		_ = unix.Close(fd)
		return -1, fmt.Errorf("vsock listen %d: %w", port, err)
	}
	return fd, nil
}

// acceptVsock accepts connections on a listening vsock socket of the guest and hands each to
// handle in its own goroutine. It only returns on error.
func acceptVsock(fd int, port uint32, handle func(*os.File)) error {
	logf("accepting connections on vsock port %d", port)
	for {
		conn, _, err := unix.Accept4(fd, unix.SOCK_CLOEXEC)
		if err != nil {
			if acceptAgain(err) {
				continue
			}
			_ = unix.Close(fd)
			return fmt.Errorf("vsock accept %d: %w", port, err)
		}
		go handle(os.NewFile(uintptr(conn), "vsock"))
	}
}

// acceptAgain reports whether an accept failed for a reason that passes, such
// as too many open files while many connections are open, and then waits a
// little: the control channel, SSH and the network must outlive a burst of
// connections, which any process in the VM can cause.
func acceptAgain(err error) bool {
	for _, errno := range []error{unix.EMFILE, unix.ENFILE, unix.ENOBUFS, unix.ENOMEM, unix.EINTR,
		unix.ECONNABORTED, unix.EAGAIN} {
		if errors.Is(err, errno) {
			time.Sleep(100 * time.Millisecond)
			return true
		}
	}
	return false
}

// reportReady tells the host process that the guest is up, with the public
// half of the SSH host key, which the host records. A failure goes to the
// console log; the host, which waits for this report, then says that the
// instance did not boot, with the end of its logs.
func reportReady(items []notices.Notice) {
	key, err := os.ReadFile(hostKey + ".pub")
	if err != nil {
		logf("read the SSH host key: %v", err)
	}
	host, err := dialHost(protocol.PortReady)
	if err != nil {
		logf("tell the host that the guest is ready: %v", err)
		return
	}
	defer func() { _ = host.Close() }()
	ready := protocol.GuestReady{Protocol: protocol.Version,
		HostKey: strings.TrimSpace(string(key)), Notices: items}
	if err := json.NewEncoder(host).Encode(ready); err != nil {
		logf("tell the host that the guest is ready: %v", err)
	}
}

// forwardToSSHD copies data both ways between a vsock connection and a new
// connection to sshd, until either side closes.
func forwardToSSHD(vsock *os.File) {
	defer func() { _ = vsock.Close() }()
	sshd, err := net.Dial("tcp", "127.0.0.1:22")
	if err != nil {
		logf("connect to sshd: %v", err)
		return
	}
	defer func() { _ = sshd.Close() }()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(sshd, vsock); done <- struct{}{} }()
	go func() { _, _ = io.Copy(vsock, sshd); done <- struct{}{} }()
	<-done
}

// runCommand runs a program and waits for it, with its output on the console.
func runCommand(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
