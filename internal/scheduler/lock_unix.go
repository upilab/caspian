//go:build unix

// The lock that makes admission and the sandbox's record one step.
//
// lockRun takes admission.lock in the run folder, waiting while another command holds it, so two
// sandboxes started together are never both admitted over the limit.
//
// Key responsibilities:
//
//   - Lock: creates the run folder and admission.lock, refusing a symbolic link in its place, and
//     takes an exclusive flock on it, waiting while another command holds it.
//   - Release: the function lockRun returns closes the file, which releases the lock.

package scheduler

import (
	"os"
	"path/filepath"
	"syscall"
)

// lockRun takes the run folder's admission lock, waiting for another
// command that holds it, and returns the function that releases it.
func lockRun(run string) (func(), error) {
	if err := os.MkdirAll(run, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(run, "admission.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}
