//go:build linux

// Setting the VM's time zone at boot.
//
// The host sends an IANA time zone name in [protocol.GuestConfig.Timezone], and the guest links
// /etc/localtime into /usr/share/zoneinfo (and writes /etc/timezone) before boot hooks and sshd
// start.
//
// Key responsibilities:
//
//   - Target selection: defaults to UTC, switches to the requested time zone when valid and
//     present in /usr/share/zoneinfo, and records a notice when falling back to UTC.
//   - Application: atomically symlinks /etc/localtime and writes /etc/timezone (or removes both
//     when the image has no zoneinfo at all, so glibc and Go default to UTC).

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"caspian/internal/protocol"
)

// Standard Linux locations for the system time zone.
const (
	etcDir      = "/etc"
	zoneinfoDir = "/usr/share/zoneinfo"
)

// timezoneTarget is the concrete time zone to apply to /etc/localtime and
// /etc/timezone: a zoneinfo file to symlink, or empty to remove /etc/localtime
// so glibc and Go default to UTC.
type timezoneTarget struct {
	name string // IANA name for /etc/timezone, or empty to remove it
	link string // path under /usr/share/zoneinfo to symlink /etc/localtime to
}

// applyTimezone configures /etc/localtime and /etc/timezone from the host's
// IANA time zone name. When it cannot apply the requested time zone, it falls
// back to UTC and returns a notice explaining why.
func applyTimezone(name string) (notice string, err error) {
	return applyTimezoneTo(etcDir, zoneinfoDir, name)
}

// applyTimezoneTo selects a target time zone (defaulting to UTC, switching to
// rawName when valid and present in zoneinfo) and applies it into etc.
func applyTimezoneTo(etc, zoneinfo, rawName string) (string, error) {
	// 1. Default target: UTC.
	utc := utcTarget(zoneinfo)
	if rawName == "" {
		return "", nil
	}

	// 2 & 3. Verify the requested time zone; switch target if valid, else keep
	// UTC with a notice.
	target, notice := selectTimezone(zoneinfo, rawName, utc)

	// 4. Apply the chosen target. If applying a non-UTC target fails, fall back
	// to UTC with a notice.
	if err := writeTimezone(etc, target); err != nil {
		if target == utc {
			return notice, err
		}
		notice = fmt.Sprintf("could not set time zone %s; falling back to UTC", target.name)
		if fallbackErr := writeTimezone(etc, utc); fallbackErr != nil {
			return notice, errors.Join(err, fallbackErr)
		}
		return notice, err
	}
	return notice, nil
}

// utcTarget returns the UTC target for zoneinfo: a symlink to Etc/UTC or UTC
// when present, else an empty target that removes /etc/localtime (UTC in glibc
// and Go).
func utcTarget(zoneinfo string) timezoneTarget {
	for _, name := range []string{"Etc/UTC", "UTC"} {
		if link := zoneinfoPath(zoneinfo, name); link != "" {
			return timezoneTarget{name: name, link: link}
		}
	}
	return timezoneTarget{}
}

// selectTimezone checks whether rawName is valid and exists in zoneinfo. When
// it does, it returns that target with no notice; otherwise it returns utc
// with a notice explaining why.
func selectTimezone(zoneinfo, rawName string, utc timezoneTarget) (timezoneTarget, string) {
	if !protocol.ValidTimezone(rawName) {
		return utc, fmt.Sprintf("time zone %q is not supported; falling back to UTC", rawName)
	}
	if link := zoneinfoPath(zoneinfo, rawName); link != "" {
		return timezoneTarget{name: rawName, link: link}, ""
	}
	return utc, fmt.Sprintf("image is missing time zone %s; falling back to UTC", rawName)
}

// zoneinfoPath returns the regular file path for name under zoneinfo, or empty
// when the image does not have it.
func zoneinfoPath(zoneinfo, name string) string {
	target := filepath.Join(zoneinfo, filepath.FromSlash(name))
	if info, err := os.Stat(target); err == nil && info.Mode().IsRegular() {
		return target
	}
	return ""
}

// writeTimezone applies target to /etc/localtime and /etc/timezone inside etc.
func writeTimezone(etc string, target timezoneTarget) error {
	localtime := filepath.Join(etc, "localtime")
	timezoneFile := filepath.Join(etc, "timezone")
	if target.link != "" {
		if err := replaceSymlink(localtime, target.link); err != nil {
			return fmt.Errorf("link %s: %w", localtime, err)
		}
	} else if err := os.Remove(localtime); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", localtime, err)
	}
	if target.name != "" {
		if err := writeFileAtomic(timezoneFile, []byte(target.name+"\n"), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", timezoneFile, err)
		}
		return nil
	}
	if err := os.Remove(timezoneFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", timezoneFile, err)
	}
	return nil
}

// replaceSymlink atomically replaces path with a symlink to target, without
// following any existing symlink at path.
func replaceSymlink(path, target string) error {
	tmp := path + ".caspian-tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
