//go:build linux

// Resolving the VM's IANA time zone name on the host when an instance starts.
//
// An explicit `timezone` in the configuration wins; otherwise Caspian reads the host's IANA time
// zone from TZ (when set), /etc/localtime's symlink into /usr/share/zoneinfo, or /etc/timezone. An
// invalid or unreadable time zone on the host returns an error so the instance does not start with
// an unexpected time zone.
//
// Key responsibilities:
//
//   - Configuration: returns a configured IANA name after validating its syntax.
//   - Host default: checks TZ, then /etc/localtime (its symlink target) and /etc/timezone.
//   - Errors: fails with a help hint pointing to system.timezone when the host's time zone is invalid.

package instance

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"caspian/internal/protocol"
	"caspian/internal/ui"
)

// timezoneSource locates time zone settings on the host; tests override its
// paths and lookupEnv.
type timezoneSource struct {
	zoneinfoDir   string
	localtimePath string
	timezonePath  string
	lookupEnv     func(string) (string, bool)
}

// systemTimezone is the host's real time zone files and environment.
var systemTimezone = timezoneSource{
	zoneinfoDir:   "/usr/share/zoneinfo",
	localtimePath: "/etc/localtime",
	timezonePath:  "/etc/timezone",
	lookupEnv:     os.LookupEnv,
}

// timezoneHelp tells the developer how to override an invalid host time zone.
const timezoneHelp = "set `timezone: UTC` (or another IANA time zone) under system in the project's caspian.yaml"

// hostTimezone returns the IANA time zone name to send to the guest:
// configured when non-empty, else the host's current time zone, or an error
// when the time zone is invalid or cannot be determined.
func hostTimezone(configured string) (string, error) {
	return systemTimezone.resolve(configured)
}

// resolve finds the IANA time zone name according to configured, TZ, and
// /etc/localtime, returning an error if invalid or unreadable.
func (s timezoneSource) resolve(configured string) (string, error) {
	if configured != "" {
		if !protocol.ValidTimezone(configured) {
			return "", ui.WithHelp(fmt.Errorf("timezone %q is not a valid IANA time zone", configured), timezoneHelp)
		}
		return configured, nil
	}
	if tz, ok := s.lookupEnv("TZ"); ok {
		return s.fromEnv(tz)
	}
	return s.fromLocaltime()
}

// fromEnv resolves a host TZ environment variable to an IANA time zone name.
//
// Supported forms (matching glibc's zoneinfo lookup):
//   - "" (set but empty): POSIX UTC, resolved to "Etc/UTC"
//   - "Europe/Lisbon" or ":Europe/Lisbon": an IANA zone name under /usr/share/zoneinfo
//   - "/usr/share/zoneinfo/Europe/Lisbon" or ":/usr/share/zoneinfo/Europe/Lisbon":
//     an absolute path inside /usr/share/zoneinfo
//
// Anything else — such as an unknown zone ("Mars/Olympus"), a path outside
// /usr/share/zoneinfo, or a raw POSIX offset rule ("CET-1CEST") — returns an
// error.
func (s timezoneSource) fromEnv(tz string) (string, error) {
	// POSIX specifies that an empty TZ means UTC.
	if tz == "" {
		return "Etc/UTC", nil
	}
	// glibc allows a leading ":" (e.g. ":Europe/Lisbon" or ":/usr/share/zoneinfo/Europe/Lisbon")
	// to force a file-based zoneinfo lookup instead of a POSIX rule.
	spec := strings.TrimPrefix(tz, ":")
	if filepath.IsAbs(spec) {
		// Map an absolute path inside zoneinfoDir back to its IANA name and
		// verify the target file exists.
		if name := s.zoneNameFromPath(spec); name != "" && s.zoneExists(name) {
			return name, nil
		}
	} else if protocol.ValidTimezone(spec) && s.zoneExists(spec) {
		// Relative IANA name (e.g. "Europe/Lisbon"): ensure it is path-safe
		// and exists under zoneinfoDir.
		return spec, nil
	}
	return "", ui.WithHelp(fmt.Errorf("host time zone %q (from TZ) is not a valid IANA time zone", tz), timezoneHelp)
}

// fromLocaltime determines the host's IANA time zone name from /etc/localtime's
// symlink target or a matching /etc/timezone file, returning an error if it
// cannot be determined.
func (s timezoneSource) fromLocaltime() (string, error) {
	if name := s.zoneNameFromPath(s.localtimePath); name != "" && s.zoneExists(name) {
		return name, nil
	}
	if name := s.zoneNameFromFile(); name != "" {
		return name, nil
	}
	if target, err := os.Readlink(s.localtimePath); err == nil {
		return "", ui.WithHelp(fmt.Errorf("host time zone (%s) is not valid or cannot be read", target), timezoneHelp)
	}
	return "", ui.WithHelp(fmt.Errorf("host time zone (/etc/localtime) cannot be determined"), timezoneHelp)
}

// zoneExists reports whether name exists as a regular file under s.zoneinfoDir.
func (s timezoneSource) zoneExists(name string) bool {
	info, err := os.Stat(filepath.Join(s.zoneinfoDir, filepath.FromSlash(name)))
	return err == nil && info.Mode().IsRegular()
}

// zoneNameFromPath extracts an IANA zone name when path or its symlink target
// lies inside s.zoneinfoDir. Checking the direct link first preserves zone
// aliases (such as Europe/Amsterdam) instead of rewriting them to another city.
func (s timezoneSource) zoneNameFromPath(path string) string {
	if target, err := os.Readlink(path); err == nil {
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		if name := zoneRelative(s.zoneinfoDir, filepath.Clean(target)); name != "" {
			return name
		}
	}
	if name := zoneRelative(s.zoneinfoDir, filepath.Clean(path)); name != "" {
		return name
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	zoneDir := s.zoneinfoDir
	if evalDir, err := filepath.EvalSymlinks(zoneDir); err == nil {
		zoneDir = evalDir
	}
	return zoneRelative(zoneDir, resolved)
}

// zoneRelative returns the IANA zone name when target is inside zoneDir,
// stripping any legacy posix/ or right/ subdirectory prefix.
func zoneRelative(zoneDir, target string) string {
	rel, err := filepath.Rel(zoneDir, target)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return ""
	}
	name := filepath.ToSlash(rel)
	for _, prefix := range []string{"posix/", "right/"} {
		name = strings.TrimPrefix(name, prefix)
	}
	if !protocol.ValidTimezone(name) {
		return ""
	}
	return name
}

// zoneNameFromFile reads /etc/timezone and accepts its name when it exists in
// s.zoneinfoDir and (if /etc/localtime exists) matches /etc/localtime's bytes,
// so a stale /etc/timezone never disagrees with /etc/localtime.
func (s timezoneSource) zoneNameFromFile() string {
	raw, err := os.ReadFile(s.timezonePath)
	if err != nil {
		return ""
	}
	name := strings.TrimSpace(string(raw))
	if !protocol.ValidTimezone(name) {
		return ""
	}
	zoneBytes, err := os.ReadFile(filepath.Join(s.zoneinfoDir, filepath.FromSlash(name)))
	if err != nil {
		return ""
	}
	if localBytes, err := os.ReadFile(s.localtimePath); err == nil && !bytes.Equal(zoneBytes, localBytes) {
		return ""
	}
	return name
}
