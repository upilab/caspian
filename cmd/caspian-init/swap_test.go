//go:build linux

package main

import (
	"encoding/binary"
	"testing"
)

// TestSwapHeader checks the header against what the kernel reads: version 1, the last page's
// number, and the magic in the page's last ten bytes.
func TestSwapHeader(t *testing.T) {
	header, err := swapHeader(3 << 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(header) != 4096 || string(header[4086:]) != "SWAPSPACE2" {
		t.Errorf("the page ends with the magic: %d bytes, %q", len(header), header[4086:])
	}
	if version := binary.LittleEndian.Uint32(header[1024:]); version != 1 {
		t.Errorf("version %d, want 1", version)
	}
	if last := binary.LittleEndian.Uint32(header[1028:]); last != 3<<30/4096-1 {
		t.Errorf("the last page is %d, want %d", last, 3<<30/4096-1)
	}
	if bad := binary.LittleEndian.Uint32(header[1032:]); bad != 0 {
		t.Errorf("%d bad pages, want none", bad)
	}
	if _, err := swapHeader(8192); err == nil {
		t.Error("a swap of two pages gave no error")
	}
}
