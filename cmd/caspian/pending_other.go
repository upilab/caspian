//go:build !linux

// The rest of a value pasted over several lines, on systems other than Linux.
//
// There, `caspian secret set` cannot tell whether a pasted value had more lines (see
// pending_linux.go).
//
// Key responsibilities:
//
//   - Stub: discardPending always reports no pending input, and discards nothing.

package main

// discardPending reports no pending input.
func discardPending(int) bool { return false }
