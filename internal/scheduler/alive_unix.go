//go:build !windows

// Whether a process runs, on Linux and macOS.
//
// [Alive] sends signal 0, which checks that a process exists without signaling it.
//
// Key responsibilities:
//
//   - Check: [Alive] reports true when signal 0 to the PID succeeds, and false for a PID of 0 or
//     less.

package scheduler

import "syscall"

// Alive reports whether a process runs: signal 0 checks without sending one.
func Alive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) == nil
}
