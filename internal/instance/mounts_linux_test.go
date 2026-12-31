//go:build linux

// Tests for the check of the shared folders before an instance starts.
//
// These tests need no VM. They check that missing host folders are named or created on request,
// and that no mount's path goes through a symbolic link below a shared folder.
package instance

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/config"
	"caspian/internal/state"
)

func TestCheckMounts(t *testing.T) {
	dir := t.TempDir()
	downloads := filepath.Join(dir, "cache", "organization1", "downloads")
	docs := filepath.Join(dir, "docs")
	var out bytes.Buffer
	m := Manager{Out: &out, Config: config.Config{Mounts: []config.Mount{
		{Host: downloads, Written: "$cache/downloads", Guest: "/cache/downloads"},
	}}}
	want := "$cache/downloads (" + downloads + ") is missing on the host.\n" +
		"Run with --create-mount-folders to create it."
	if err := m.checkMounts(); err == nil || err.Error() != want {
		t.Errorf("one missing folder:\n%v\nwant:\n%s", err, want)
	}
	m.Config.Mounts = append(m.Config.Mounts, config.Mount{Host: docs, Written: docs, Guest: "/docs"})
	want = "$cache/downloads (" + downloads + ") is missing on the host.\n" + docs + " is missing on the host.\n" +
		"Run with --create-mount-folders to create them."
	if err := m.checkMounts(); err == nil || err.Error() != want {
		t.Errorf("two missing folders:\n%v\nwant:\n%s", err, want)
	}
	if _, err := os.Stat(downloads); !os.IsNotExist(err) {
		t.Error("nothing is created without --create-mount-folders")
	}
	m.CreateMountFolders = true
	if err := m.checkMounts(); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{downloads, docs} {
		if info, err := os.Stat(folder); err != nil || !info.IsDir() {
			t.Errorf("%s is created: %v", folder, err)
		}
	}
	want = "     Created  $cache/downloads (" + downloads + ")  mount folder\n" +
		"     Created  " + docs + "  mount folder\n"
	if out.String() != want {
		t.Errorf("output %q", out.String())
	}
	m.CreateMountFolders = false
	if err := m.checkMounts(); err != nil {
		t.Errorf("existing folders pass: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	m.Config.Mounts = []config.Mount{{Host: filepath.Join(dir, "file"), Written: filepath.Join(dir, "file")}}
	if err := m.checkMounts(); err == nil {
		t.Error("a file is not a folder")
	}
}

func TestNoLinkInsideASharedFolder(t *testing.T) {
	root := t.TempDir()
	paths := state.Paths{State: filepath.Join(root, "state")}
	downloads := filepath.Join(root, "cache", "downloads")
	if err := os.MkdirAll(downloads, 0o755); err != nil {
		t.Fatal(err)
	}
	// Another instance shares downloads, as it last started.
	other := config.Config{Mounts: []config.Mount{{Host: downloads, Written: "$cache/downloads", Guest: "/d"}}}
	if err := os.MkdirAll(filepath.Join(paths.State, "organization1", "project2", "main"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(paths.State, "organization1", "project2", "main", configFile), other); err != nil {
		t.Fatal(err)
	}
	models := filepath.Join(downloads, "models")
	mine := []config.Mount{{Host: models, Written: "$cache/downloads/models", Guest: "/m"}}
	if err := os.MkdirAll(models, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := checkSharedLinks(paths, mine); err != nil {
		t.Errorf("a real folder inside a shared one: %v", err)
	}
	// That instance's VM replaced models with a link to a folder of the user's.
	if err := os.Remove(models); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), models); err != nil {
		t.Fatal(err)
	}
	err := checkSharedLinks(paths, mine)
	if err == nil || !strings.Contains(err.Error(), "goes through the symbolic link "+models) {
		t.Errorf("a link inside a shared folder: %v", err)
	}
	// A link of the user's own, outside any shared folder, is fine.
	data := filepath.Join(root, "data")
	if err := os.Symlink(t.TempDir(), data); err != nil {
		t.Fatal(err)
	}
	if err := checkSharedLinks(paths, []config.Mount{{Host: data, Written: data, Guest: "/data"}}); err != nil {
		t.Errorf("a link outside shared folders: %v", err)
	}
}
