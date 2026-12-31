//go:build !linux

// The attributes of the processes a VM runs in, on other systems.
//
// Caspian runs no VM outside Linux, so the processes need no attributes.
//
// Key responsibilities:
//
//   - Attributes: childAttributes returns nil, so the processes start with the defaults.

package cloudhypervisor

import "syscall"

// childAttributes returns nothing outside Linux.
func childAttributes() *syscall.SysProcAttr { return nil }
