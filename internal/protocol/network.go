// Package protocol defines what the host and caspian-init say to each other over vsock.
//
// The guest binary depends only on this package and internal/notices, so it stays small and
// static.
//
// Key responsibilities:
//
//   - Boot: [GuestConfig], what the host tells the guest at boot, with its [Host]s and [Share]s.
//   - Network: the vsock ports of the guest's traffic, the header that names a forwarded TCP
//     connection's destination, and DNS messages with their length prefix.
//   - The other files: the control channel (control.go), shell sessions (shell.go), the disks'
//     roles (disks.go) and builds (build.go).
package protocol

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net/netip"
	"strings"
)

// HostCID is the vsock context ID of the host, as seen from the guest.
const HostCID = 2

// Vsock ports on which the instance's host process accepts the guest's
// network traffic.
const (
	// PortTCP carries one outgoing TCP connection per vsock connection.
	PortTCP = 1024
	// PortDNS carries DNS queries, each framed as in DNS over TCP.
	PortDNS = 1053
	// PortConfig gives the guest its configuration at boot, as one JSON
	// GuestConfig; the host closes the connection after it.
	PortConfig = 1025
	// PortBuild carries one build in the builder VM: the host sends the build
	// context as a tar stream and ends its side; the guest sends the build log
	// and finally one line that starts with BuildResultPrefix.
	PortBuild = 1026
)

// GuestConfig is what the host tells the guest at boot.
type GuestConfig struct {
	// AuthorityPEM is the certificate of the instance's authority, which the
	// guest adds to its trust store.
	AuthorityPEM string `json:"authority_pem,omitempty"`
	// Env holds the services' environment variables, placeholders included.
	Env map[string]string `json:"env,omitempty"`
	// GitCredentials are the lines of /etc/caspian/git-credentials, in the
	// format of Git's store helper: the URL of each service host that gives
	// Git its placeholder, with the user name and placeholder in it.
	GitCredentials []string `json:"git_credentials,omitempty"`
	// GitUser is the author of Git's commits in the VM, from the
	// configuration's user section.
	GitUser GitUser `json:"git_user"`
	// GitRemoteUsers are the authors of the services whose entry has a
	// git.user, in the order of the entries: each is the author in the
	// repositories whose remote is on its service's hosts.
	GitRemoteUsers []GitRemoteUser `json:"git_remote_users,omitempty"`
	// SSHKey is Caspian's public key, which may log in as the dev user.
	SSHKey string `json:"ssh_key,omitempty"`
	// Hostname is the VM's host name.
	Hostname string `json:"hostname,omitempty"`
	// Hosts are the names for machines, which the guest writes to /etc/hosts.
	Hosts []Host `json:"hosts,omitempty"`
	// Shares are the shared folders to mount.
	Shares []Share `json:"shares,omitempty"`
	// AgentsMD is the generated AGENTS.md, which the guest writes to
	// /work/AGENTS.md on every boot.
	AgentsMD string `json:"agents_md,omitempty"`
	// ConfigYAML is the instance's configuration as `caspian config show`
	// prints it, which the guest writes to /etc/caspian/config.yaml on every
	// boot.
	ConfigYAML string `json:"config_yaml,omitempty"`
	// Timezone is the VM's IANA time zone name (such as "Europe/Lisbon").
	Timezone string `json:"timezone,omitempty"`
}

// GitUser is an author name and email for Git's configuration. An empty
// one is not written.
type GitUser struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
}

// GitRemoteUser is the author of commits in the repositories with a remote
// whose URL matches one of Remotes, which are patterns of Git's
// `includeIf "hasconfig:remote.*.url:<pattern>"`. What User leaves empty
// comes from [GuestConfig.GitUser]: the guest fills it in.
type GitRemoteUser struct {
	Remotes []string `json:"remotes"`
	User    GitUser  `json:"user"`
}

// Host is a name for a machine and its IPv4 address.
type Host struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// Share is one shared folder: the virtiofs tag the hypervisor exports and
// the absolute path where the guest mounts it.
type Share struct {
	Tag  string `json:"tag"`
	Path string `json:"path"`
}

// maxHeader bounds the header line, so a broken peer cannot make the other
// side read forever.
const maxHeader = 256

// WriteTCPHeader starts a forwarded connection: one line naming the address
// the guest program connected to, followed by the connection's data.
func WriteTCPHeader(w io.Writer, dst netip.AddrPort) error {
	_, err := fmt.Fprintf(w, "TCP %s\n", dst)
	return err
}

// ReadTCPHeader reads the line written by WriteTCPHeader and returns the
// original destination. The reader must keep buffering the data that follows.
func ReadTCPHeader(r *bufio.Reader) (netip.AddrPort, error) {
	line, err := readLine(r)
	if err != nil {
		return netip.AddrPort{}, err
	}
	target, ok := strings.CutPrefix(line, "TCP ")
	if !ok {
		return netip.AddrPort{}, fmt.Errorf("not a TCP header: %q", line)
	}
	dst, err := netip.ParseAddrPort(target)
	// An IPv6 zone ("%1") would make the address escape the checks of the
	// host's own networks while Linux ignores it when dialing.
	if err == nil && dst.Addr().Zone() != "" {
		return netip.AddrPort{}, fmt.Errorf("an address with a zone: %q", target)
	}
	return dst, err
}

// readLine reads one line of at most maxHeader bytes, without its newline.
func readLine(r *bufio.Reader) (string, error) {
	var b strings.Builder
	for b.Len() < maxHeader {
		c, err := r.ReadByte()
		if err != nil {
			return "", err
		}
		if c == '\n' {
			return b.String(), nil
		}
		b.WriteByte(c)
	}
	return "", fmt.Errorf("header longer than %d bytes", maxHeader)
}

// WriteDNSMessage writes one DNS message with the two-byte length prefix of
// DNS over TCP.
func WriteDNSMessage(w io.Writer, msg []byte) error {
	if len(msg) > 0xFFFF {
		return fmt.Errorf("DNS message of %d bytes is too long", len(msg))
	}
	var length [2]byte
	binary.BigEndian.PutUint16(length[:], uint16(len(msg)))
	if _, err := w.Write(length[:]); err != nil {
		return err
	}
	_, err := w.Write(msg)
	return err
}

// ReadDNSMessage reads one message written by WriteDNSMessage.
func ReadDNSMessage(r io.Reader) ([]byte, error) {
	var length [2]byte
	if _, err := io.ReadFull(r, length[:]); err != nil {
		return nil, err
	}
	msg := make([]byte, binary.BigEndian.Uint16(length[:]))
	if _, err := io.ReadFull(r, msg); err != nil {
		return nil, err
	}
	return msg, nil
}
