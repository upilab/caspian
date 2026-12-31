//go:build linux

// An instance's disk space.
//
// Both jobs are one call to the kernel each, so the VM needs no resize2fs or fstrim.
//
// Key responsibilities:
//
//   - Growth: a file system grows to the whole disk when the host has made the disk bigger.
//   - Trimming: the space files free goes back to the host, at start and daily, so the sparse
//     disk files on the host shrink again.

package main

import (
	"fmt"
	"io"
	"math"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The kernel's requests for ext4's online growth and for trimming, which the
// golang.org/x/sys package does not name.
const (
	ext4ResizeFS = 0x40086610 // EXT4_IOC_RESIZE_FS: _IOW('f', 16, __u64)
	fitrim       = 0xC0185879 // FITRIM: _IOWR('X', 121, struct fstrim_range)
)

// trimInterval is how often a running instance gives freed space back to the
// host, besides at start. Ubuntu trims weekly; an instance's builds create and
// delete more.
const trimInterval = 24 * time.Hour

// trimDirs are the mount points of the overlay and work disks' file systems,
// opened before the switch into the root file system: the overlay disk is
// only mounted in the initramfs, which the VM cannot reach afterwards.
var trimDirs []*os.File

// growFS grows the ext4 file system mounted at dir to the whole of device, so
// a disk the host made bigger is used whole. The kernel does nothing when the
// file system already fills the device.
func growFS(device, dir string) error {
	size, err := deviceSize(device)
	if err != nil {
		return err
	}
	var before unix.Statfs_t
	if err := unix.Statfs(dir, &before); err != nil {
		return err
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	blocks := uint64(size) / uint64(before.Bsize)
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(), ext4ResizeFS, uintptr(unsafe.Pointer(&blocks))); errno != 0 {
		return fmt.Errorf("grow the file system of %s: %w", device, errno)
	}
	var after unix.Statfs_t
	if err := unix.Statfs(dir, &after); err == nil && after.Blocks > before.Blocks {
		logf("grew the file system of %s to %d GB", device, size>>30)
	}
	return nil
}

// deviceSize returns the size of a block device in bytes.
func deviceSize(device string) (int64, error) {
	f, err := os.Open(device)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	return f.Seek(0, io.SeekEnd)
}

// keepForTrim opens dir, a disk's mount point, for trimLoop.
func keepForTrim(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	trimDirs = append(trimDirs, f)
	return nil
}

// trimLoop tells the disks which blocks their file systems no longer use, at
// start and then every trimInterval, so the sparse disk files on the host
// shrink again. Without it, every file ever written would keep its space on
// the host after being deleted. It never returns.
func trimLoop() {
	for {
		for _, dir := range trimDirs {
			if err := trim(dir); err != nil {
				logf("trim %s: %v", dir.Name(), err)
			}
		}
		time.Sleep(trimInterval)
	}
}

// fstrimRange is the kernel's struct fstrim_range: the part of a file system
// to trim, and the smallest free extent worth trimming.
type fstrimRange struct {
	start, length, minLength uint64
}

// trim trims the whole file system that dir belongs to.
func trim(dir *os.File) error {
	r := fstrimRange{length: math.MaxUint64}
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, dir.Fd(), fitrim, uintptr(unsafe.Pointer(&r))); errno != 0 {
		return errno
	}
	return nil
}
