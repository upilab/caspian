//go:build linux

// Tests for the shell's terminal.
//
// These tests need no VM. They check that a terminal type the image does not describe falls back
// to xterm-256color.
package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUsableTerm(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x", "xterm-256color"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "73"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "73", "screen"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	old := terminfoDirs
	terminfoDirs = []string{dir}
	t.Cleanup(func() { terminfoDirs = old })
	for term, want := range map[string]string{
		"xterm-256color": "xterm-256color", "screen": "screen", "xterm-kitty": fallbackTerm, "": fallbackTerm,
		"../x/xterm-256color": fallbackTerm,
	} {
		if got := usableTerm(term); got != want {
			t.Errorf("%q: %q, want %q", term, got, want)
		}
	}
}
