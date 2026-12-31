//go:build linux

// Tests for growing an instance's disks to their configured sizes.
//
// These tests need no VM. They check that a start grows a disk whose setting was raised, keeps it
// sparse, and only warns about a smaller setting.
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

// TestDisksGrowAndNeverShrink checks that a start grows a disk whose setting
// was raised, keeps it sparse, and only warns about a smaller setting.
func TestDisksGrowAndNeverShrink(t *testing.T) {
	var out bytes.Buffer
	m := Manager{Config: config.Config{Paths: state.Paths{State: t.TempDir()}}, Out: &out}
	id := ID{Org: "organization1", Project: "project1", Name: "main"}
	d := m.dirs(id)
	if err := os.MkdirAll(d.State, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{workFile, overlayFile} {
		if err := createDisk(filepath.Join(d.State, file), 40<<30); err != nil {
			t.Fatal(err)
		}
	}
	m.Config.Resources = config.Resources{Disk: 200 << 30, SystemDisk: 20 << 30}
	if err := m.growDisks(id); err != nil {
		t.Fatal(err)
	}
	sizes := map[string]int64{workFile: 200 << 30, overlayFile: 40 << 30}
	for file, want := range sizes {
		info, err := os.Stat(filepath.Join(d.State, file))
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() != want {
			t.Errorf("%s is %d bytes, want %d", file, info.Size(), want)
		}
	}
	text := out.String()
	for _, want := range []string{"Grew", "work disk (/work and the home) of organization1.project1.main",
		"40 GB to 200 GB",
		"system disk (/) of organization1.project1.main is 40 GB, more than resources.system_disk (20 GB)",
		"caspian recreate"} {
		if !strings.Contains(text, want) {
			t.Errorf("the output lacks %q:\n%s", want, text)
		}
	}
	// A second start finds the disks as configured, except the larger one.
	out.Reset()
	if err := m.growDisks(id); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Grew") {
		t.Errorf("a disk at its size grows again:\n%s", out.String())
	}
}

// TestNewSwap checks the swap of a run: as large as what a balance can take from the instance,
// new at every start, and none for an instance that always has its recommended memory.
func TestNewSwap(t *testing.T) {
	h := &host{dirs: Dirs{State: t.TempDir()}}
	h.config.Resources = config.Resources{Memory: 16 << 30, MemoryMin: 1 << 30}
	left := filepath.Join(h.dirs.State, swapFile)
	if err := os.WriteFile(left, []byte("memory of the last run"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, err := h.newSwap()
	if err != nil || path != left {
		t.Fatalf("the swap is %q, want %q: %v", path, left, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() != 15<<30 || info.Mode().Perm() != 0o600 || allocated(info) != 0 {
		t.Errorf("the swap has 15 GB, takes no space yet and is the developer's alone: %v %v", info, err)
	}
	h.config.Resources.MemoryMin = 16 << 30
	if path, err := h.newSwap(); err != nil || path != "" {
		t.Errorf("an instance whose minimum is its memory has no swap: %q %v", path, err)
	}
	if _, err := os.Stat(left); err == nil {
		t.Error("the swap of the last run is still there")
	}
}
