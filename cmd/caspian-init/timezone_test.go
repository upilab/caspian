//go:build linux

// Tests for setting the VM's time zone at boot and falling back to UTC.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyTimezoneWithZoneinfo(t *testing.T) {
	etc := t.TempDir()
	zoneinfo := t.TempDir()
	lisbonFile := filepath.Join(zoneinfo, "Europe/Lisbon")
	utcFile := filepath.Join(zoneinfo, "Etc/UTC")
	for path, data := range map[string][]byte{
		lisbonFile: []byte("TZif2-lisbon"),
		utcFile:    []byte("TZif2-utc"),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(utcFile, filepath.Join(etc, "localtime")); err != nil {
		t.Fatal(err)
	}

	notice, err := applyTimezoneTo(etc, zoneinfo, "Europe/Lisbon")
	if err != nil || notice != "" {
		t.Fatalf("applyTimezoneTo = (%q, %v), want empty notice and nil error", notice, err)
	}
	target, err := os.Readlink(filepath.Join(etc, "localtime"))
	if err != nil || target != lisbonFile {
		t.Errorf("localtime link = %q (%v), want %q", target, err, lisbonFile)
	}
	tz, err := os.ReadFile(filepath.Join(etc, "timezone"))
	if err != nil || string(tz) != "Europe/Lisbon\n" {
		t.Errorf("/etc/timezone = %q (%v), want Europe/Lisbon\\n", tz, err)
	}

	// Switching back to Etc/UTC on a later boot replaces the symlink.
	notice, err = applyTimezoneTo(etc, zoneinfo, "Etc/UTC")
	if err != nil || notice != "" {
		t.Fatalf("switch to UTC = (%q, %v)", notice, err)
	}
	target, err = os.Readlink(filepath.Join(etc, "localtime"))
	if err != nil || target != utcFile {
		t.Errorf("after switch to UTC: link = %q (%v), want %q", target, err, utcFile)
	}
}

func TestApplyTimezoneMissingInImageFallsBackToUTC(t *testing.T) {
	// With Etc/UTC in the image, missing Europe/Lisbon falls back to Etc/UTC
	// with a notice and replaces any stale /etc/localtime from an earlier boot.
	etc := t.TempDir()
	zoneinfo := t.TempDir()
	utcFile := filepath.Join(zoneinfo, "Etc/UTC")
	if err := os.MkdirAll(filepath.Dir(utcFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(utcFile, []byte("TZif2-utc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(etc, "localtime"), []byte("TZif2-old"), 0o644); err != nil {
		t.Fatal(err)
	}

	notice, err := applyTimezoneTo(etc, zoneinfo, "Europe/Lisbon")
	if err != nil || !strings.Contains(notice, "Europe/Lisbon") || !strings.Contains(notice, "UTC") {
		t.Fatalf("missing zone in image = (%q, %v), want UTC fallback notice", notice, err)
	}
	target, err := os.Readlink(filepath.Join(etc, "localtime"))
	if err != nil || target != utcFile {
		t.Errorf("localtime link = %q (%v), want %q", target, err, utcFile)
	}
	tz, _ := os.ReadFile(filepath.Join(etc, "timezone"))
	if string(tz) != "Etc/UTC\n" {
		t.Errorf("/etc/timezone = %q, want Etc/UTC\\n", tz)
	}

	// Without any zoneinfo at all, /etc/localtime and /etc/timezone are removed
	// so glibc and Go default to UTC cleanly.
	emptyZoneinfo := t.TempDir()
	notice, err = applyTimezoneTo(etc, emptyZoneinfo, "Europe/Lisbon")
	if err != nil || !strings.Contains(notice, "Europe/Lisbon") || !strings.Contains(notice, "UTC") {
		t.Fatalf("empty zoneinfo fallback = (%q, %v)", notice, err)
	}
	if _, err := os.Lstat(filepath.Join(etc, "localtime")); !os.IsNotExist(err) {
		t.Errorf("stale /etc/localtime remained: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(etc, "timezone")); !os.IsNotExist(err) {
		t.Errorf("stale /etc/timezone remained: %v", err)
	}
}

func TestApplyTimezoneInvalidName(t *testing.T) {
	etc := t.TempDir()
	zoneinfo := t.TempDir()
	if err := os.WriteFile(filepath.Join(etc, "localtime"), []byte("TZif2-old"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Invalid name falls back to UTC with a notice.
	notice, err := applyTimezoneTo(etc, zoneinfo, "../etc/passwd")
	if err != nil || !strings.Contains(notice, "UTC") {
		t.Fatalf("invalid input = (%q, %v), want UTC fallback notice", notice, err)
	}
	if _, err := os.Lstat(filepath.Join(etc, "localtime")); !os.IsNotExist(err) {
		t.Errorf("stale /etc/localtime should be removed on UTC fallback without zoneinfo: %v", err)
	}
}
