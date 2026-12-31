// Tests for the wait for a shared folder's previous virtiofsd.
//
// These tests need no VM: the test holds the pid file's lock as a virtiofsd would. They check
// that there is nothing to wait for without a pid file or a holder, that the wait ends when the
// previous one exits, that it gives up after its time, and that Ctrl-C (its context) ends it.
package cloudhypervisor

import (
	"context"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"caspian/internal/vm"
)

// lockPidFile takes the lock on the socket's pid file as virtiofsd does.
func lockPidFile(t *testing.T, socket string) *os.File {
	t.Helper()
	f, err := os.OpenFile(socket+".pid", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestWaitForPrevious(t *testing.T) {
	share := vm.Share{Tag: "share1", Dir: "/home/dev/repos"}
	socket := shareSocket(t.TempDir(), share)
	if err := waitForPrevious(context.Background(), socket, share); err != nil {
		t.Errorf("no pid file, nothing to wait for: %v", err)
	}

	// The previous virtiofsd exits while the next one waits.
	previous := lockPidFile(t, socket)
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = previous.Close()
	}()
	start := time.Now()
	err := waitForPrevious(context.Background(), socket, share)
	if err != nil || time.Since(start) < 250*time.Millisecond {
		t.Errorf("waits until the previous one exits: %v after %s", err, time.Since(start))
	}
	if err := waitForPrevious(context.Background(), socket, share); err != nil {
		t.Errorf("a pid file nobody holds, nothing to wait for: %v", err)
	}

	// One that does not exit in time.
	defer func(wait time.Duration) { previousWait = wait }(previousWait)
	previousWait = 200 * time.Millisecond
	stuck := lockPidFile(t, socket)
	defer func() { _ = stuck.Close() }()
	err = waitForPrevious(context.Background(), socket, share)
	if err == nil || !strings.Contains(err.Error(), "the virtiofsd for /home/dev/repos from the instance's last run "+
		"is still exiting after 200ms") {
		t.Errorf("gives up after previousWait: %v", err)
	}

	// Ctrl-C while it waits.
	previousWait = time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := waitForPrevious(ctx, socket, share); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("stops when its context ends: %v", err)
	}
}
