//go:build linux

// Tests for writing the generated AGENTS.md.
//
// These tests need no VM. They check that a file is written with its content and mode, and that
// no temporary file is left behind.
package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteFileAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AGENTS.md")
	for _, text := range []string{"first\n", "second\n"} {
		if err := writeFileAtomic(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		info, _ := os.Stat(path)
		if err != nil || string(data) != text || info.Mode().Perm() != 0o644 {
			t.Errorf("got %q, mode %v, %v; want %q, 644", data, info.Mode().Perm(), err, text)
		}
	}
	if _, err := os.Stat(path + ".caspian-tmp"); err == nil {
		t.Error("the temporary file is left behind")
	}
}
