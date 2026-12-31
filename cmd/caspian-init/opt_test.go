//go:build linux

// Tests for Caspian's programs in the VM.
//
// These tests need no VM and no root. They check that each program of the release folder gets a
// link, that a link from an earlier boot is made again while a file of the image's own stays,
// and that builds get the folder and each program as read-only mounts. The mount itself needs
// root and is tested in a VM (test/release_test.go).

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// optFolder makes an /opt/caspian folder with the programs given, and a
// subfolder that is not a program.
func optFolder(t *testing.T, programs ...string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bin", "not-a-program"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range programs {
		if err := os.WriteFile(filepath.Join(dir, "bin", name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLinkOptLinksEachProgram(t *testing.T) {
	opt := optFolder(t, "one", "two")
	local := filepath.Join(t.TempDir(), "usr", "local", "bin")
	// An earlier boot's link, to a program that has moved, and the image's
	// own file with a program's name.
	if err := os.MkdirAll(local, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/old/one", filepath.Join(local, "one")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "two"), []byte("the image's"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := linkOpt(filepath.Join(opt, "bin"), local); err != nil {
		t.Fatal(err)
	}
	target, err := os.Readlink(filepath.Join(local, "one"))
	if err != nil || target != filepath.Join(opt, "bin", "one") {
		t.Errorf("one links to %q (%v)", target, err)
	}
	if data, err := os.ReadFile(filepath.Join(local, "two")); err != nil || string(data) != "the image's" {
		t.Errorf("the image's own two stays: %q (%v)", data, err)
	}
	if _, err := os.Lstat(filepath.Join(local, "not-a-program")); err == nil {
		t.Error("a folder in bin is not linked")
	}
}

func TestLinkOptWithoutTheFolder(t *testing.T) {
	local := t.TempDir()
	if err := linkOpt(filepath.Join(t.TempDir(), "missing"), local); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(local); len(entries) != 0 {
		t.Errorf("nothing is linked: %v", entries)
	}
}

func TestOptVolumes(t *testing.T) {
	opt := optFolder(t, "one")
	got, err := optVolumes(opt)
	if err != nil {
		t.Fatal(err)
	}
	want := "--volume " + opt + ":/opt/caspian:ro --volume " + filepath.Join(opt, "bin", "one") +
		":/usr/local/bin/one:ro"
	if strings.Join(got, " ") != want {
		t.Errorf("volumes:\n%s\nwant:\n%s", strings.Join(got, " "), want)
	}
	if got, err := optVolumes(filepath.Join(t.TempDir(), "missing")); err != nil || got != nil {
		t.Errorf("no folder, no volumes: %v (%v)", got, err)
	}
}
