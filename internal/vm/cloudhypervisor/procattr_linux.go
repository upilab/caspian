// The attributes of the processes a VM runs in, on Linux.
//
// Cloud Hypervisor and virtiofsd die with the process that started them, the instance's host
// process: a VM never outlives it, even when the host process is killed.
//
// Key responsibilities:
//
//   - Parent death: childAttributes asks the kernel to send SIGKILL to the processes when their
//     parent dies.

package cloudhypervisor

import "syscall"

// childAttributes are the attributes of the processes a VM runs in.
func childAttributes() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
