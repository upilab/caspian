//go:build linux

// Tests for finding disks by serial and detecting formatted disks.
//
// These tests need no VM. They use a fake /sys/block and disk files with and without an ext4
// superblock.
package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindDisks(t *testing.T) {
	sysBlock := t.TempDir()
	for name, serial := range map[string]string{"vda": "image\n", "vdb": "overlay\n", "vdc": "work\n", "loop0": ""} {
		dir := filepath.Join(sysBlock, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "serial"), []byte(serial), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	disks, err := findDisks(sysBlock)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"image": "/dev/vda", "overlay": "/dev/vdb", "work": "/dev/vdc"}
	if len(disks) != len(want) {
		t.Fatalf("got %v, want %v", disks, want)
	}
	for serial, device := range want {
		if disks[serial] != device {
			t.Errorf("%s: got %q, want %q", serial, disks[serial], device)
		}
	}
}

func TestHasExt4(t *testing.T) {
	blank := filepath.Join(t.TempDir(), "blank.img")
	if err := os.WriteFile(blank, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	if formatted, err := hasExt4(blank); err != nil || formatted {
		t.Fatalf("blank disk: formatted=%v err=%v", formatted, err)
	}
	disk := make([]byte, 4096)
	disk[ext4MagicOffset], disk[ext4MagicOffset+1] = 0x53, 0xEF
	ext4 := filepath.Join(t.TempDir(), "ext4.img")
	if err := os.WriteFile(ext4, disk, 0o600); err != nil {
		t.Fatal(err)
	}
	if formatted, err := hasExt4(ext4); err != nil || !formatted {
		t.Fatalf("formatted disk: formatted=%v err=%v", formatted, err)
	}
}
