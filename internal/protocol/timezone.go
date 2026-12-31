// Time zone name check shared by the host and caspian-init.
//
// The host sends an IANA time zone name in [GuestConfig.Timezone] at boot, and the guest links
// /etc/localtime to /usr/share/zoneinfo/<name> before boot hooks and sshd start.
//
// Key responsibilities:
//
//   - Path safety: [ValidTimezone] checks that a name is a safe relative IANA zone path.

package protocol

import "strings"

// ValidTimezone reports whether name is a safe relative IANA time zone path
// (such as "Europe/Lisbon" or "Etc/UTC"), never empty, "Local", or a path
// traversal. Membership in the IANA database is checked on the host by
// internal/config (with embedded time/tzdata) and in the guest against
// /usr/share/zoneinfo, so caspian-init's initramfs stays small.
func ValidTimezone(name string) bool {
	if name == "" || len(name) > 128 || name == "Local" {
		return false
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
		for i := range len(part) {
			c := part[i]
			ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
				c == '_' || c == '+' || c == '-' || c == '.'
			if !ok {
				return false
			}
		}
	}
	return true
}
