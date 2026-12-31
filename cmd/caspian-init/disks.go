//go:build linux

// Finding the instance's disks and formatting the blank ones.
//
// Caspian gives each disk a serial ("image", "overlay", "work"), so the guest never relies on the
// order in which they appear. A disk without an ext4 superblock is formatted with the static
// mke2fs of the initramfs, as a new instance's overlay.img and work.img are on their first boot.
//
// Key responsibilities:
//
//   - Lookup: maps each serial to its device node, from the virtio disks (vd*) in /sys/block.
//   - Formatting: reads the ext4 magic number and runs mke2fs when it is missing; the builder
//     formats a new build cache disk the same way.

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// ext4MagicOffset is where the ext2/3/4 superblock magic number (0xEF53,
// little-endian) sits on a formatted disk.
const ext4MagicOffset = 1080

// mke2fs is the static mke2fs that the initramfs carries.
const mke2fs = "/sbin/mke2fs"

// findDisks maps each disk's serial to its device node, reading the virtio
// block devices listed under sysBlock (normally /sys/block).
func findDisks(sysBlock string) (map[string]string, error) {
	entries, err := os.ReadDir(sysBlock)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "vd") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	disks := map[string]string{}
	for _, name := range names {
		serial, err := os.ReadFile(filepath.Join(sysBlock, name, "serial"))
		if err != nil {
			return nil, fmt.Errorf("read the serial of %s: %w", name, err)
		}
		if s := strings.TrimSpace(string(serial)); s != "" {
			disks[s] = "/dev/" + name
		}
	}
	return disks, nil
}

// formatIfBlank creates an ext4 file system on device unless it already has
// one, so a new instance's blank overlay.img and work.img are formatted on
// their first boot and the host needs no file-system tools.
func formatIfBlank(device string) error {
	formatted, err := hasExt4(device)
	if err != nil {
		return err
	}
	if formatted {
		return nil
	}
	logf("formatting %s", device)
	cmd := exec.Command(mke2fs, "-q", "-F", "-t", "ext4", "-m", "0",
		"-E", "lazy_itable_init=1,lazy_journal_init=1", device)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("format %s: %w", device, err)
	}
	return nil
}

// hasExt4 reports whether device carries an ext2/3/4 superblock.
func hasExt4(device string) (bool, error) {
	f, err := os.Open(device)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	magic := make([]byte, 2)
	if _, err := f.ReadAt(magic, ext4MagicOffset); err != nil {
		return false, fmt.Errorf("read %s: %w", device, err)
	}
	return magic[0] == 0x53 && magic[1] == 0xEF, nil
}
