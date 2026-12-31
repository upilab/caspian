//go:build !linux

// The lifecycle of instances on systems other than Linux.
//
// Caspian has no backend there yet, so every command that needs a running instance fails,
// saying that instances need Linux with KVM.
//
// Key responsibilities:
//
//   - Commands: [Manager.Start], [Manager.Shell], [RunHost] and every other command that needs a
//     running instance fail with the error that instances need Linux with KVM.
//   - Status: no process is a host process, [DiskUse] reports no use, and a file's allocated
//     size is its size.

package instance

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"

	"caspian/internal/protocol"
	"caspian/internal/state"
)

// errNeedsLinux explains why instances cannot run here.
var errNeedsLinux = errors.New("instances need Linux with KVM")

// HostCommand is the hidden command of the host process.
const HostCommand = "internal-host"

// isHostProcess finds no host process: instances need Linux with KVM.
func isHostProcess(int, Dirs) bool { return false }

// Create fails: instances need Linux with KVM.
func (m Manager) Create(context.Context, ID) error { return errNeedsLinux }

// Start fails: instances need Linux with KVM.
func (m Manager) Start(context.Context, ID) error { return errNeedsLinux }

// Stop fails: instances need Linux with KVM.
func (m Manager) Stop(context.Context, ID, bool) error { return errNeedsLinux }

// Connect fails: instances need Linux with KVM.
func (m Manager) Connect(context.Context, ID, string) (io.Closer, error) { return nil, errNeedsLinux }

// Connect fails: instances need Linux with KVM.
func Connect(context.Context, state.Paths, ID, string, func() (Manager, error)) (io.Closer, error) {
	return nil, errNeedsLinux
}

// Delete fails: instances need Linux with KVM.
func (m Manager) Delete(context.Context, ID) error { return errNeedsLinux }

// Restart fails: instances need Linux with KVM.
func (m Manager) Restart(context.Context, ID, bool) error { return errNeedsLinux }

// allocated returns a file's size: no other system runs Caspian's VMs, whose
// disks are sparse files.
func allocated(info fs.FileInfo) int64 { return info.Size() }

// DiskUse returns nothing: instances need Linux with KVM.
func DiskUse(state.Paths, ID) (system, work int64) { return 0, 0 }

// Recreate fails: instances need Linux with KVM.
func (m Manager) Recreate(context.Context, ID) error { return errNeedsLinux }

// StopForRebuild fails: instances need Linux with KVM.
func (m Manager) StopForRebuild(context.Context, ID) (bool, func(), error) {
	return false, func() {}, errNeedsLinux
}

// AfterRebuild fails: instances need Linux with KVM.
func (m Manager) AfterRebuild(context.Context, ID, bool) error { return errNeedsLinux }

// RunHost fails: instances need Linux with KVM.
func RunHost(context.Context, state.Home, string, string) error { return errNeedsLinux }

// DialSSH fails: instances need Linux with KVM.
func DialSSH(state.Paths, ID) (net.Conn, error) { return nil, errNeedsLinux }

// Shell fails: instances need Linux with KVM.
func (m Manager) Shell(context.Context, ID, []string, *os.File, *os.File, *os.File) (int, error) {
	return 1, errNeedsLinux
}

// Processes fails: instances need Linux with KVM.
func (m Manager) Processes(ID) ([]protocol.Process, error) { return nil, errNeedsLinux }

// Logs fails: instances need Linux with KVM.
func (m Manager) Logs(ID, io.Writer, int) error { return errNeedsLinux }

// memoryNow returns zeros: no instance runs here.
func memoryNow(Dirs) (has, given int64, over bool) { return 0, 0, false }

// guestStats returns nothing: no instance runs here.
func guestStats(Dirs) (protocol.GuestStats, bool) { return protocol.GuestStats{}, false }
