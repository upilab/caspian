// SSH names of instances and their host keys.
//
// SSH names end in .caspian; internal/instance finds the instance a name means. An instance's host
// key, as its guest reported it, lives in the instance's folder, and ssh asks for it through
// `caspian ssh-known-hosts`.
//
// Key responsibilities:
//
//   - Host keys: [ValidHostKey] accepts one public key on one line only, so a guest cannot add
//     lines of its own, such as @cert-authority, to what ssh reads.
//   - Known hosts: [KnownHostsLine], the line `caspian ssh-known-hosts` gives ssh.

package ssh

import (
	"regexp"
	"strings"
)

// Domain ends every SSH name of an instance.
const Domain = ".caspian"

// hostKeyPattern is one public key on one line: its type, its base64 data
// and an optional comment without line breaks.
var hostKeyPattern = regexp.MustCompile(
	`^(ssh-ed25519|ecdsa-sha2-nistp(256|384|521)|ssh-rsa) [A-Za-z0-9+/]+=*( [^\r\n]*)?$`)

// ValidHostKey reports whether key is one SSH public key on one line, so a
// guest cannot add lines of its own, such as @cert-authority, to what ssh
// reads as known hosts.
func ValidHostKey(key string) bool {
	return hostKeyPattern.MatchString(strings.TrimSpace(key))
}

// KnownHostsLine is the line `caspian ssh-known-hosts` gives ssh: the name
// ssh looks up, then the instance's host key.
func KnownHostsLine(host, key string) string {
	return host + " " + strings.TrimSpace(key)
}
