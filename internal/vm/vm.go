// Package vm is the sandbox interface, which keeps the hypervisor away from the rest of Caspian.
//
// A sandbox has a root file system, volumes and a guest channel, which also carries all of its
// network traffic. Disk formats, vsock and kernel command lines stay inside the backend, so later
// backends (gVisor, the native hypervisors of macOS and Windows) need no change to the code that
// uses this package; Cloud Hypervisor is the only backend in phase 1.
//
// Key responsibilities:
//
//   - Description: [Spec] describes a sandbox to start, with its [Disk]s, found by role in the
//     guest, and its [Share]s, host folders the guest mounts by tag.
//   - Interfaces: [Backend] starts sandboxes, and [Sandbox] is a running one.
package vm

import (
	"context"
	"net"
)

// Disk is one disk of a sandbox. Role is one of the protocol.Disk* names; the
// guest finds its disks by role.
type Disk struct {
	Role     string
	Path     string
	ReadOnly bool
}

// Share is a shared folder: a host folder the guest mounts by its tag. The
// host user's files appear in the guest as owned by GuestUID and GuestGID,
// and every file the guest writes belongs to the host user.
type Share struct {
	Tag      string
	Dir      string
	GuestUID int
	GuestGID int
}

// Spec describes a sandbox to start.
type Spec struct {
	// Name identifies the sandbox in messages.
	Name string
	// Builder starts the guest as the builder VM instead of an instance.
	Builder bool
	// CPUs is the number of vCPUs.
	CPUs int
	// Memory is the recommended memory in bytes: the size the sandbox boots with and never
	// passes.
	Memory int64
	// MemoryAtBoot is the memory the sandbox is given when it boots, in bytes, when that is less
	// than Memory: its balloon holds the rest from the start. Zero gives it all of Memory.
	MemoryAtBoot int64
	// Disks are the root file system and the volumes.
	Disks []Disk
	// Shares are the shared folders.
	Shares []Share
	// Ports are the host ports the guest connects to (protocol.Port*). The
	// backend listens on them before the guest starts, so no connection is
	// lost.
	Ports []uint32
	// RunDir holds the sandbox's sockets and logs while it runs.
	RunDir string
}

// Sandbox is a running sandbox.
type Sandbox interface {
	// Listener returns the listener of one of the spec's ports.
	Listener(port uint32) net.Listener
	// Dial connects to a port the guest listens on.
	Dial(port uint32) (net.Conn, error)
	// Wait returns when the sandbox has stopped.
	Wait() error
	// Stop stops the sandbox and waits for it.
	Stop() error
	// Memory returns, in bytes, the memory the sandbox has now and the memory it was given. It
	// has more than it was given while its balloon is still filling, after its guest took memory
	// back from the balloon, or when its guest switched the balloon off.
	Memory() (has, given int64, err error)
	// GiveMemory gives the sandbox this much of its recommended memory, in bytes; its balloon
	// takes the rest. It returns at once: the guest's balloon follows within seconds.
	GiveMemory(bytes int64) error
}

// Backend starts sandboxes.
type Backend interface {
	Start(ctx context.Context, spec Spec) (Sandbox, error)
	// Attach returns a running sandbox from its run folder, for a process
	// other than the one that started it, such as `caspian stop`.
	Attach(runDir string) Sandbox
}
