//go:build linux

// The guest's boot mode and the dev user's IDs.
//
// The mode comes from the kernel command line, and the IDs from the image's passwd file.
// Everything else an instance needs at boot, the host process sends over vsock
// (protocol.GuestConfig).
//
// Key responsibilities:
//
//   - Mode: the caspian.mode parameter of the kernel command line, "builder" for the builder VM
//     and empty for an instance.
//   - User IDs: the user and group IDs of a user in a passwd file; a missing user is an error
//     that says the image must provide it.

package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// readMode returns the caspian.mode parameter of the kernel command line in
// path (normally /proc/cmdline): "builder" for the builder VM, empty for an
// instance. It is the only parameter the host puts there.
func readMode(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	for _, field := range strings.Fields(string(data)) {
		if mode, ok := strings.CutPrefix(field, "caspian.mode="); ok {
			return mode, nil
		}
	}
	return "", nil
}

// lookupUser returns the user and group IDs of name in a passwd file.
func lookupUser(passwd, name string) (uid, gid int, err error) {
	f, err := os.Open(passwd)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), ":")
		if len(fields) < 4 || fields[0] != name {
			continue
		}
		if uid, err = strconv.Atoi(fields[2]); err != nil {
			return 0, 0, fmt.Errorf("%s: user %s: %w", passwd, name, err)
		}
		if gid, err = strconv.Atoi(fields[3]); err != nil {
			return 0, 0, fmt.Errorf("%s: user %s: %w", passwd, name, err)
		}
		return uid, gid, nil
	}
	if err := scanner.Err(); err != nil {
		return 0, 0, err
	}
	return 0, 0, fmt.Errorf("%s: no user %s; the image must provide it", passwd, name)
}
