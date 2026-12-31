//go:build linux

// Tests for the work disk's layout version.
//
// These tests need no VM. They check that a disk without the file gets layout 1, and that a later
// layout or a file that is not a version number is refused.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckWorkLayout(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, layoutFile)
	if err := checkWorkLayout(dir); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "1\n" {
		t.Errorf("a disk without the file gets layout 1: %q", data)
	}
	if err := checkWorkLayout(dir); err != nil {
		t.Errorf("layout 1 is this Caspian's: %v", err)
	}
	for content, want := range map[string]string{
		"2\n":    "has layout 2, from a later Caspian",
		"what\n": "is not a version number",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := checkWorkLayout(dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", content, err)
		}
	}
}
