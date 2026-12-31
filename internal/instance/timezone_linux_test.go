//go:build linux

// Tests for host time zone resolution.
package instance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// makeZoneinfo builds a fake zoneinfo tree.
func makeZoneinfo(t *testing.T, zones map[string][]byte) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "zoneinfo")
	for name, data := range zones {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestTimezoneResolve(t *testing.T) {
	lisbon := []byte("TZif2-lisbon")
	tokyo := []byte("TZif2-tokyo")
	utc := []byte("TZif2-utc")
	brussels := []byte("TZif2-brussels")

	zoneinfo := makeZoneinfo(t, map[string][]byte{
		"Europe/Lisbon":   lisbon,
		"Asia/Tokyo":      tokyo,
		"Etc/UTC":         utc,
		"Europe/Brussels": brussels,
	})
	// Europe/Amsterdam is an alias symlink to Europe/Brussels, as in tzdata.
	if err := os.Symlink("../Europe/Brussels", filepath.Join(zoneinfo, "Europe/Amsterdam")); err != nil {
		t.Fatal(err)
	}

	etc := t.TempDir()
	localtime := filepath.Join(etc, "localtime")
	timezoneFile := filepath.Join(etc, "timezone")
	if err := os.Symlink(filepath.Join(zoneinfo, "Europe/Lisbon"), localtime); err != nil {
		t.Fatal(err)
	}

	noEnv := func(string) (string, bool) { return "", false }
	src := timezoneSource{zoneinfoDir: zoneinfo, localtimePath: localtime, timezonePath: timezoneFile, lookupEnv: noEnv}

	// Normal desktop: TZ unset, /etc/localtime symlinks to Europe/Lisbon.
	name, err := src.resolve("")
	if err != nil || name != "Europe/Lisbon" {
		t.Errorf("symlink localtime = (%q, %v), want (Europe/Lisbon, nil)", name, err)
	}

	// Explicit config wins over TZ and /etc/localtime.
	withTZ := src
	withTZ.lookupEnv = func(k string) (string, bool) { return "Etc/UTC", k == "TZ" }
	name, err = withTZ.resolve("Asia/Tokyo")
	if err != nil || name != "Asia/Tokyo" {
		t.Errorf("configured timezone = (%q, %v), want (Asia/Tokyo, nil)", name, err)
	}
	if _, err := withTZ.resolve("../etc/passwd"); err == nil {
		t.Errorf("invalid configured timezone was accepted")
	}

	// TZ env var overrides /etc/localtime when config is unset.
	for _, envVal := range []string{"Asia/Tokyo", ":Asia/Tokyo", ":" + filepath.Join(zoneinfo, "Asia/Tokyo")} {
		withTZ.lookupEnv = func(k string) (string, bool) { return envVal, k == "TZ" }
		name, err = withTZ.resolve("")
		if err != nil || name != "Asia/Tokyo" {
			t.Errorf("TZ=%q -> (%q, %v), want (Asia/Tokyo, nil)", envVal, name, err)
		}
	}

	// Empty TZ means UTC.
	withTZ.lookupEnv = func(k string) (string, bool) { return "", k == "TZ" }
	name, err = withTZ.resolve("")
	if err != nil || name != "Etc/UTC" {
		t.Errorf("TZ=\"\" -> (%q, %v), want (Etc/UTC, nil)", name, err)
	}

	// Unsupported TZ returns an error.
	withTZ.lookupEnv = func(k string) (string, bool) { return "Mars/Olympus", k == "TZ" }
	if name, err := withTZ.resolve(""); err == nil || !strings.Contains(err.Error(), "Mars/Olympus") {
		t.Errorf("unsupported TZ -> (%q, %v), want error mentioning Mars/Olympus", name, err)
	}

	// Alias symlink preserves the chosen zone name (Europe/Amsterdam, not Brussels).
	_ = os.Remove(localtime)
	if err := os.Symlink(filepath.Join(zoneinfo, "Europe/Amsterdam"), localtime); err != nil {
		t.Fatal(err)
	}
	name, err = src.resolve("")
	if err != nil || name != "Europe/Amsterdam" {
		t.Errorf("alias symlink = (%q, %v), want (Europe/Amsterdam, nil)", name, err)
	}

	// Copied /etc/localtime (regular file): accepts /etc/timezone only when bytes agree.
	_ = os.Remove(localtime)
	if err := os.WriteFile(localtime, lisbon, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(timezoneFile, []byte("Europe/Lisbon\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	name, err = src.resolve("")
	if err != nil || name != "Europe/Lisbon" {
		t.Errorf("copied localtime + matching /etc/timezone = (%q, %v)", name, err)
	}
	if err := os.WriteFile(timezoneFile, []byte("Asia/Tokyo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if name, err := src.resolve(""); err == nil {
		t.Errorf("copied localtime + stale /etc/timezone = (%q, nil), want error", name)
	}

	// Dangling /etc/localtime symlink returns an error.
	_ = os.Remove(localtime)
	_ = os.Remove(timezoneFile)
	if err := os.Symlink(filepath.Join(zoneinfo, "Mars/Olympus"), localtime); err != nil {
		t.Fatal(err)
	}
	if name, err := src.resolve(""); err == nil || !strings.Contains(err.Error(), "Mars/Olympus") {
		t.Errorf("dangling localtime = (%q, %v), want error mentioning Mars/Olympus", name, err)
	}

	// Missing /etc/localtime returns an error.
	_ = os.Remove(localtime)
	if name, err := src.resolve(""); err == nil {
		t.Errorf("missing localtime = (%q, nil), want error", name)
	}
}
