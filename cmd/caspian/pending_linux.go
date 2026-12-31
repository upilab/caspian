//go:build linux

// The rest of a value pasted over several lines, for `caspian secret set`, on Linux.
//
// The first line ends the hidden prompt, and the rest would otherwise reach the next prompt,
// visible, or the shell; discardPending finds it and throws it away.
//
// Key responsibilities:
//
//   - Discard: turns off the terminal's canonical mode and echo, reads what is waiting, with a
//     tenth of a second for the rest of a paste, and restores the terminal; it reports whether
//     anything was there.

package main

import "golang.org/x/sys/unix"

// discardPending reports whether the terminal on fd holds input that arrived
// with the value just read, and discards it. It reads with the line
// discipline's canonical mode off, so a line not yet ended counts too, and
// waits a tenth of a second for the rest of a paste.
func discardPending(fd int) bool {
	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return false
	}
	raw := *old
	raw.Lflag &^= unix.ICANON | unix.ECHO
	raw.Cc[unix.VMIN] = 0
	raw.Cc[unix.VTIME] = 1
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &raw); err != nil {
		return false
	}
	defer func() { _ = unix.IoctlSetTermios(fd, unix.TCSETS, old) }()
	found := false
	buf := make([]byte, 4096)
	for {
		n, err := unix.Read(fd, buf)
		if n <= 0 || err != nil {
			return found
		}
		found = true
	}
}
