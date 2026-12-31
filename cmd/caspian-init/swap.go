//go:build linux

// The instance's swap.
//
// The host gives an instance a blank disk for its swap at every start. The guest writes the swap's
// header itself, as mkswap does, because the initramfs carries no mkswap and the image may have
// none, and then tells the kernel to use it.

package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The layout of a swap's first page (union swap_header in the kernel's include/linux/swap.h):
// the version and the number of the last page after 1024 bytes that the kernel leaves alone, and
// the magic at the page's end.
const (
	swapPage    = 4096
	swapInfo    = 1024
	swapVersion = 1
	swapMagic   = "SWAPSPACE2"
	swapFewest  = 16 // pages: a swap needs room after its header
)

// swapDiscard is swapon's SWAP_FLAG_DISCARD: the kernel tells the disk which pages of the swap
// are free again, so the swap's sparse file on the host shrinks, as the disks do when they are
// trimmed.
const swapDiscard = 0x10000

// swapHeader returns the first page of a swap of this many bytes.
func swapHeader(size int64) ([]byte, error) {
	pages := size / swapPage
	if pages < swapFewest || pages > 1<<32 {
		return nil, fmt.Errorf("a swap of %d bytes", size)
	}
	header := make([]byte, swapPage)
	binary.LittleEndian.PutUint32(header[swapInfo:], swapVersion)
	binary.LittleEndian.PutUint32(header[swapInfo+4:], uint32(pages-1))
	copy(header[swapPage-len(swapMagic):], swapMagic)
	return header, nil
}

// startSwap makes the device a swap and tells the kernel to use it.
func startSwap(device string) error {
	f, err := os.OpenFile(device, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err == nil {
		var header []byte
		if header, err = swapHeader(size); err == nil {
			_, err = f.WriteAt(header, 0)
		}
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	path, err := unix.BytePtrFromString(device)
	if err != nil {
		return err
	}
	if _, _, errno := unix.Syscall(unix.SYS_SWAPON, uintptr(unsafe.Pointer(path)), swapDiscard, 0); errno != 0 {
		return fmt.Errorf("swapon %s: %w", device, errno)
	}
	return nil
}
