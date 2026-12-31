//go:build linux

// Tests for the parts of a build that need no VM.
//
// These tests check replacing a version, cutting the image's disk to its file system, finding
// FROM the base, the suggested next version, reading the builder's log, and finding the work
// folders that stopped builds left.
package image

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"caspian/internal/state"
	"caspian/internal/ui"
)

func TestCheckReplace(t *testing.T) {
	store := storeWithImage(t)
	ref := Ref{Org: "organization1", Name: "project1", Version: "3"}
	if err := checkReplace(store, Ref{Org: "organization1", Name: "project1", Version: "4"}, false, false); err != nil {
		t.Errorf("a new version builds: %v", err)
	}
	err := checkReplace(store, ref, false, false)
	if h := helpOf(err); !strings.Contains(h, "--force") || !strings.Contains(h, `project.image: "project1:4"`) {
		t.Errorf("an existing version needs --force, or the next version: %v (%s)", err, h)
	}
	if err := checkReplace(store, ref, true, false); err != nil {
		t.Errorf("--force rebuilds an unused version: %v", err)
	}
	useImage(t, store, "main", "organization1/project1:3")
	err = checkReplace(store, ref, true, false)
	if h := helpOf(err); !strings.Contains(h, "bump the version") {
		t.Errorf("without recreating its instances, an image in use is never replaced: %v (%s)", err, h)
	}
	if err := checkReplace(store, ref, true, true); err != nil {
		t.Errorf("--force replaces an image in use when its instances are recreated: %v", err)
	}
}

func TestShrinkToFileSystem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image.ext4")
	if err := createSparse(path, 1<<30); err != nil {
		t.Fatal(err)
	}
	// A superblock: 5000 blocks of 4096 bytes (log 2), 64-bit with a zero
	// high count.
	super := make([]byte, 1024)
	binary.LittleEndian.PutUint32(super[0x04:], 5000)
	binary.LittleEndian.PutUint32(super[0x18:], 2)
	binary.LittleEndian.PutUint16(super[0x38:], 0xEF53)
	binary.LittleEndian.PutUint32(super[0x60:], 0x80)
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(super, 1024); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	size, err := shrinkToFileSystem(path)
	if err != nil || size != 5000*4096 {
		t.Fatalf("size %d, %v", size, err)
	}
	if info, _ := os.Stat(path); info.Size() != 5000*4096 {
		t.Errorf("file size %d", info.Size())
	}
	empty := filepath.Join(t.TempDir(), "empty")
	if err := createSparse(empty, 1<<20); err != nil {
		t.Fatal(err)
	}
	if _, err := shrinkToFileSystem(empty); err == nil {
		t.Error("a disk without ext4 is refused")
	}
}

func TestFromBase(t *testing.T) {
	dir := t.TempDir()
	for containerfile, want := range map[string]string{
		"FROM caspian/1/ubuntu:26.04\nRUN true\n":                          "base",
		"# tools\nfrom caspian/1/ubuntu:26.04 AS tools\n":                  "base",
		"FROM --platform=linux/amd64 localhost/caspian/1/ubuntu:26.04\n":   "base",
		"FROM docker.io/library/ubuntu:26.04\nRUN echo caspian/1/ubuntu\n": "not",
		"FROM caspian/1/debian:13\n":                                       "error",
		"FROM caspian/2/ubuntu:26.04\n":                                    "error",
	} {
		path := filepath.Join(dir, "Containerfile")
		if err := os.WriteFile(path, []byte(containerfile), 0o644); err != nil {
			t.Fatal(err)
		}
		fromBase, err := StartsFromBase(path)
		got := map[bool]string{true: "base", false: "not"}[fromBase]
		if err != nil {
			got = "error"
			if !strings.Contains(err.Error(), "start FROM caspian/1/ubuntu:26.04") {
				t.Errorf("%q: the error names the base: %v", containerfile, err)
			}
		}
		if got != want {
			t.Errorf("%q: %s, want %s (%v)", containerfile, got, want, err)
		}
	}
}

// helpOf returns the help of an error, "" without one.
func helpOf(err error) string {
	var h ui.HelpError
	if errors.As(err, &h) {
		return h.Help
	}
	return ""
}

func TestNextVersion(t *testing.T) {
	for v, want := range map[string]string{"3": "4", "10": "11", "2026.1": "2026.1.1"} {
		if got := nextVersion(v); got != want {
			t.Errorf("%s: %s, want %s", v, got, want)
		}
	}
}

func TestReadJobLog(t *testing.T) {
	log := "STEP 1/2: FROM ubuntu\n" +
		"evil \x1b]52;c;cm0gLXJmIH4=\x07title\x1b[2J\n" + // a RUN step's output
		"CASPIAN-BUILD-IMAGE \x1b]0;owned\x07\n" + // a fake ID, before the real one
		"CASPIAN-BUILD-DEV 1000 1000\n" +
		"CASPIAN-BUILD-IMAGE sha256:c05c7f3061c023d3de7644c7bb984530ce858f1a69eaeaee4194d865d989e88b\n" +
		"CASPIAN-BUILD-RESULT ok\n"
	var out strings.Builder
	result, err := readJobLog(strings.NewReader(log), &out)
	if err != nil || !result.succeeded || result.dev.uid != 1000 ||
		result.dev.imageID != "sha256:c05c7f3061c023d3de7644c7bb984530ce858f1a69eaeaee4194d865d989e88b" {
		t.Fatalf("result %+v, %v", result, err)
	}
	if strings.ContainsRune(out.String(), 0x1b) || strings.ContainsRune(out.String(), 0x07) {
		t.Errorf("control characters reached the terminal: %q", out.String())
	}
	result, _ = readJobLog(strings.NewReader("CASPIAN-BUILD-IMAGE \x1b]0;owned\x07\n"), &out)
	if result.dev.imageID != "" {
		t.Errorf("a malformed image ID is kept: %q", result.dev.imageID)
	}
}

func TestUnfinishedBuilds(t *testing.T) {
	dir := t.TempDir()
	paths := state.Paths{State: filepath.Join(dir, "state"), Cache: filepath.Join(dir, "cache")}
	work := filepath.Join(paths.Images("organization1"), "project1", WorkPrefix+"2")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	// An org without a build cache never built anything.
	if folders, release, err := UnfinishedBuilds(paths, "organization1"); err != nil || len(folders) > 0 {
		t.Errorf("without a build cache: %v %v", folders, err)
	} else {
		release()
	}
	if err := os.MkdirAll(filepath.Dir(paths.BuildCache("organization1")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.BuildCache("organization1"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	folders, release, err := UnfinishedBuilds(paths, "organization1")
	if err != nil || len(folders) != 1 || folders[0] != work {
		t.Errorf("the stopped build's folder: %v %v", folders, err)
	}
	// While the lock is held, a build cannot start, and another look finds
	// the build cache in use.
	if again, _, err := UnfinishedBuilds(paths, "organization1"); err != nil || len(again) > 0 {
		t.Errorf("a build of the org runs: %v %v", again, err)
	}
	release()

	// A running build holds the lock: its work folder is not a leftover.
	f, err := os.Open(paths.BuildCache("organization1"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if folders, _, err := UnfinishedBuilds(paths, "organization1"); err != nil || len(folders) > 0 {
		t.Errorf("while a build runs: %v %v", folders, err)
	}
}
