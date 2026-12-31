//go:build windows

// Whether a process runs, on Windows.
//
// Windows runs no sandboxes in phase 1, so [Alive] always reports false.
//
// Key responsibilities:
//
//   - Check: [Alive] reports false for every PID.

package scheduler

// Alive reports false: no sandbox runs on Windows in phase 1.
func Alive(int) bool { return false }
