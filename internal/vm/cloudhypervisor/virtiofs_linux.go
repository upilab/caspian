// The wait for a shared folder's previous virtiofsd, on Linux.
//
// A virtiofsd that served the VM's last run may still be exiting when the next run starts.
// waitForPrevious waits, up to 30 seconds, until no virtiofsd holds the lock on the socket's pid
// file, which a new one could not take.
//
// Key responsibilities:
//
//   - Wait: tries the flock on the socket's pid file every 100 milliseconds; a missing pid file
//     means there is no previous virtiofsd.
//   - Timeout: after 30 seconds, an error says to try again in a minute; the wait also stops when
//     ctx ends.

package cloudhypervisor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"time"

	"caspian/internal/vm"
)

// previousWait is how long a shared folder's virtiofsd waits for the
// previous one to exit. A virtiofsd keeps a file open for every file the VM
// has looked at, up to its limit of open files, and keeps the lock on its pid
// file until it has closed them all.
var previousWait = 30 * time.Second

// waitForPrevious waits until no virtiofsd holds the lock on the socket's pid
// file, which virtiofsd takes at its start (flock) and holds until it exits:
// a new one cannot start before. It stops when ctx ends.
func waitForPrevious(ctx context.Context, socket string, share vm.Share) error {
	f, err := os.Open(socket + ".pid")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	// Closing the file releases the lock taken below.
	defer func() { _ = f.Close() }()
	deadline := time.Now().Add(previousWait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return fmt.Errorf("check for a previous virtiofsd for %s: %w", share.Dir, err)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the virtiofsd for %s from the instance's last run is still exiting after %s; "+
				"try again in a minute", share.Dir, previousWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
