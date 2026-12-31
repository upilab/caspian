// Shared folders: one virtiofsd per folder.
//
// Caspian uses the distribution's virtiofsd, which confines itself to the folder in its own
// namespaces, and Cloud Hypervisor connects to each through a vhost-user socket in the sandbox's
// run folder.
//
// Key responsibilities:
//
//   - Start: finds virtiofsd, starts one per folder after the folder's previous one has exited,
//     and waits for its socket; a virtiofsd that stops at start fails with its last log line.
//   - Ownership: maps the host user and the guest's user to each other, so the guest's user owns
//     the host user's files and every file the guest writes belongs to the host user.
//   - Stop: stops the virtiofsd processes and waits until they have exited.

package cloudhypervisor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"caspian/internal/ui"
	"caspian/internal/vm"
)

// virtiofsdPaths are where distributions install virtiofsd, which is often
// not on PATH.
var virtiofsdPaths = []string{"/usr/libexec/virtiofsd", "/usr/lib/virtiofsd", "/usr/lib/qemu/virtiofsd"}

// FindVirtiofsd returns the path of the distribution's virtiofsd, or "".
func FindVirtiofsd() string {
	for _, path := range virtiofsdPaths {
		if info, err := os.Stat(path); err == nil && info.Mode()&0o111 != 0 {
			return path
		}
	}
	if path, err := exec.LookPath("virtiofsd"); err == nil {
		return path
	}
	return ""
}

// socketWait is how long a virtiofsd may take to create its socket, and to
// exit once stopped.
const socketWait = 5 * time.Second

// daemon is a running virtiofsd.
type daemon struct {
	cmd *exec.Cmd
	// exited is closed once the process has exited and been reaped.
	exited chan struct{}
}

// shareSocket is the vhost-user socket of a shared folder.
func shareSocket(runDir string, share vm.Share) string {
	return filepath.Join(runDir, "virtiofs-"+share.Tag+".sock")
}

// startVirtiofsd starts one virtiofsd per shared folder and waits until each
// has created its socket. It returns the processes, which the caller stops
// once cloud-hypervisor has exited; on an error, or when ctx ends, none is
// left running.
func startVirtiofsd(ctx context.Context, spec vm.Spec) ([]daemon, error) {
	if len(spec.Shares) == 0 {
		return nil, nil
	}
	path := FindVirtiofsd()
	if path == "" {
		return nil, ui.WithHelp(errors.New("shared folders need the distribution's virtiofsd"),
			"install it with `sudo apt install virtiofsd`")
	}
	var started []daemon
	for _, share := range spec.Shares {
		d, err := startOneVirtiofsd(ctx, path, spec.RunDir, share)
		if err != nil {
			stopVirtiofsd(started)
			return nil, err
		}
		started = append(started, d)
	}
	return started, nil
}

// startOneVirtiofsd starts the virtiofsd of one shared folder, logging to the
// run folder, and waits for its socket. It first waits for the folder's
// virtiofsd from the last run, if that one is still exiting. Both waits stop
// when ctx ends.
func startOneVirtiofsd(ctx context.Context, path, runDir string, share vm.Share) (daemon, error) {
	socket := shareSocket(runDir, share)
	if err := waitForPrevious(ctx, socket, share); err != nil {
		return daemon{}, err
	}
	_ = os.Remove(socket)
	logPath := filepath.Join(runDir, "virtiofsd-"+share.Tag+".log")
	log, err := os.Create(logPath)
	if err != nil {
		return daemon{}, err
	}
	defer func() { _ = log.Close() }()
	cmd := exec.Command(path, virtiofsdArguments(socket, share, os.Getuid(), os.Getgid())...)
	cmd.SysProcAttr = childAttributes()
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		return daemon{}, fmt.Errorf("start virtiofsd for %s: %w", share.Dir, err)
	}
	d := daemon{cmd: cmd, exited: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(d.exited) }()
	deadline := time.After(socketWait)
	for {
		if _, err := os.Stat(socket); err == nil {
			return d, nil
		}
		select {
		case <-ctx.Done():
			stopVirtiofsd([]daemon{d})
			return daemon{}, ctx.Err()
		case <-d.exited:
			return daemon{}, fmt.Errorf("virtiofsd for %s stopped: %s; see %s", share.Dir,
				lastLogLine(logPath, d.cmd.ProcessState.String()), logPath)
		case <-deadline:
			stopVirtiofsd([]daemon{d})
			return daemon{}, fmt.Errorf("virtiofsd for %s did not create its socket in %s; see %s",
				share.Dir, socketWait, logPath)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// lastLogLine returns the last line of a virtiofsd log without its time and
// level, such as "Error creating pid file …", or otherwise when the log is
// empty. The error shows it because the next start of the share overwrites
// the log.
func lastLogLine(logPath, otherwise string) string {
	data, _ := os.ReadFile(logPath)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if line == "" {
		return otherwise
	}
	// virtiofsd's lines start with "[<time> <level> <module>] ".
	if _, message, found := strings.Cut(line, "] "); found && strings.HasPrefix(line, "[") {
		return message
	}
	return line
}

// idLimit is one past the largest uid or gid virtiofsd translates.
const idLimit = 4294967295

// virtiofsdArguments returns virtiofsd's command line for one folder. The
// host user (uid, gid) and the share's guest user map to each other, so the
// guest's user owns the host user's files; a file the guest writes as anyone
// else, root included, also belongs to the host user, since virtiofsd runs as
// that user and could not give it another owner.
func virtiofsdArguments(socket string, share vm.Share, uid, gid int) []string {
	args := []string{"--socket-path=" + socket, "--shared-dir=" + share.Dir}
	args = append(args, translate("uid", share.GuestUID, uid)...)
	return append(args, translate("gid", share.GuestGID, gid)...)
}

// translate returns the options that map one guest id and one host id to
// each other and every other guest id to the host id. virtiofsd refuses
// ranges that overlap, so the other ids are the ranges below and above the
// guest id.
func translate(kind string, guest, host int) []string {
	args := []string{fmt.Sprintf("--translate-%s=map:%d:%d:1", kind, guest, host)}
	if guest > 0 {
		args = append(args, fmt.Sprintf("--translate-%s=squash-guest:0:%d:%d", kind, host, guest))
	}
	return append(args, fmt.Sprintf("--translate-%s=squash-guest:%d:%d:%d", kind, guest+1, host, idLimit-guest-1))
}

// stopVirtiofsd stops the given virtiofsd processes and waits until they
// have exited. Each also stops by itself when cloud-hypervisor disconnects;
// this covers a failed start and a virtiofsd that lingers.
func stopVirtiofsd(daemons []daemon) {
	for _, d := range daemons {
		_ = d.cmd.Process.Kill()
	}
	for _, d := range daemons {
		select {
		case <-d.exited:
		case <-time.After(socketWait):
		}
	}
}
