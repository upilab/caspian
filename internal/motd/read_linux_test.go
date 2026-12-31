//go:build linux

// Tests for reading the VM for the welcome.
//
// These tests need no VM. They check that the instance's name comes from the configuration file
// as the host writes it, or from the host name without one, and that the memory is read from
// meminfo.

package motd

import (
	"os"
	"path/filepath"
	"testing"

	"caspian/internal/instructions"
	"caspian/internal/notices"
)

func TestInstance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	text := instructions.ConfigFile("organization1.project1.main", "project:\n  name: project1\n")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := instance(path); got != "organization1.project1.main" {
		t.Errorf("the name from the file the host writes: %q", got)
	}
	host, _ := os.Hostname()
	if got := instance(filepath.Join(t.TempDir(), "missing.yaml")); got != host {
		t.Errorf("without the file, the host name %q: %q", host, got)
	}
}

func TestMemTotal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meminfo")
	if err := os.WriteFile(path, []byte("MemTotal:        4028492 kB\nMemFree:  123 kB\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := memTotal(path); got != 4028492*1024 {
		t.Errorf("memTotal = %d", got)
	}
	if got := memTotal(filepath.Join(t.TempDir(), "missing")); got != 0 {
		t.Errorf("no file: %d", got)
	}
}

func TestReadNotices(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notices.json")
	store := notices.Store{Path: path}
	if err := store.Add(notices.Notice{
		Key:      "timezone",
		Severity: notices.SeverityWarning,
		Message:  "host time zone fallback",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Add(notices.Notice{Message: "\x1b[31mcleaned\x1b[0m"}); err != nil {
		t.Fatal(err)
	}
	got := readNotices(path)
	if len(got) != 2 || got[0].Text != "host time zone fallback" || got[1].Text != "?[31mcleaned?[0m" {
		t.Errorf("readNotices = %+v", got)
	}
	if missing := readNotices(filepath.Join(t.TempDir(), "missing.json")); len(missing) != 0 {
		t.Errorf("missing notices file = %+v, want empty", missing)
	}
}

// The memory the VM has is its total without what the balloon holds, which the kernel counts as
// used memory.
func TestMemoryWithoutTheBalloon(t *testing.T) {
	dir := t.TempDir()
	meminfo, vmstat := filepath.Join(dir, "meminfo"), filepath.Join(dir, "vmstat")
	if err := os.WriteFile(meminfo, []byte("MemTotal:        4025376 kB\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	total := uint64(4025376) * 1024
	page := uint64(os.Getpagesize())
	for pages, want := range map[string][2]uint64{
		"0":        {total, 0},
		"786432":   {total - 786432*page, total},
		"99999999": {total, 0}, // a balloon above the total is not believed
		"x":        {total, 0},
	} {
		text := "nr_free_pages 1\nnr_balloon_pages " + pages + "\nballoon_inflate 5\n"
		if err := os.WriteFile(vmstat, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if has, of := memory(meminfo, vmstat); has != want[0] || of != want[1] {
			t.Errorf("nr_balloon_pages %s: memory = %d of %d, want %d of %d", pages, has, of, want[0], want[1])
		}
	}
	if has, of := memory(meminfo, filepath.Join(dir, "missing")); has != total || of != 0 {
		t.Errorf("without vmstat: memory = %d of %d", has, of)
	}
}
