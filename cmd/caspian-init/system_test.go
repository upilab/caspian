//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestProtectWorkingSet checks what the kernel's file gets, and that a kernel without the file
// does not stop the boot.
func TestProtectWorkingSet(t *testing.T) {
	file := filepath.Join(t.TempDir(), "min_ttl_ms")
	if err := os.WriteFile(file, []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	protectWorkingSet(file)
	if got, _ := os.ReadFile(file); string(got) != "1000" {
		t.Errorf("the kernel's file holds %q, want 1000", got)
	}
	protectWorkingSet(filepath.Join(t.TempDir(), "missing", "min_ttl_ms"))
}
