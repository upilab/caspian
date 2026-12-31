// Package network is the host side of Caspian's vsock-only networking.
//
// For every connection the guest forwards, it works out the destination's name, applies the
// instance's allow rules, opens the connection from the host and logs the decision; it also
// answers the guest's DNS queries and remembers which names resolved to which addresses. This file
// holds the allow rules.
//
// Key responsibilities:
//
//   - Parsing: [ParseRules] reads names, wildcards, tcp:// names, addresses and subnets with
//     ports, and "*"; a tcp:// rule that names a name for a machine (network.hosts) means its address.
//   - Matching: a connection matches by name and port, or by address alone for "*" and address
//     rules.
//   - The public internet: "*" leaves out the host itself, its networks, the local and reserved
//     ranges and the metadata endpoint, and does not resolve local names.
//   - DNS: [AllowsName] lets the guest resolve only the names some rule allows, so DNS cannot
//     carry data out.
package network

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// Rule is one rule of network.allow.
type Rule struct {
	// Text is the entry as written, shown in the connection log.
	Text string
	// all is true for "*", which allows every TCP destination on the public
	// internet (see isPublic).
	all bool
	// name is a host name, or "*.suffix" for every name below suffix; empty
	// for address rules.
	name string
	// prefix is the address or subnet of an address rule.
	prefix netip.Prefix
	// ports lists the allowed ports; empty means every port.
	ports []portRange
}

// portRange is an inclusive range of TCP ports.
type portRange struct{ first, last uint16 }

// webPorts are the ports a bare name allows: HTTP and HTTPS.
var webPorts = []portRange{{80, 80}, {443, 443}}

// ParseRules parses the rules of network.allow:
//
//	"pypi.org", "*.npmjs.org"            names: HTTP and HTTPS (ports 80 and 443)
//	"tcp://git.organization1.example:22" name + port
//	"tcp://10.20.0.15:5000-5010"         address + port range
//	"tcp://10.20.0.0/24"                 subnet, every port
//	"*"                                  every TCP destination on the public internet
//
// hosts holds the names for machines, in lower case. A tcp:// rule naming one of
// them means its address, so no DNS lookup is needed to match it: the VM
// finds the address in /etc/hosts and connects to it directly. A plain rule
// naming one is refused, since it would wait for a lookup that never comes.
func ParseRules(entries []string, hosts map[string]netip.Addr) ([]Rule, error) {
	rules := make([]Rule, 0, len(entries))
	for _, entry := range entries {
		rule, err := parseRule(entry, hosts)
		if err != nil {
			return nil, fmt.Errorf("allow %q: %w", entry, err)
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

// parseRule parses one allow entry.
func parseRule(entry string, hosts map[string]netip.Addr) (Rule, error) {
	if entry == "*" {
		return Rule{Text: entry, all: true}, nil
	}
	target, isTCP := strings.CutPrefix(entry, "tcp://")
	if !isTCP {
		// A plain name is matched against what the VM's DNS lookups
		// returned, and a name for a machine is never looked up.
		if _, ok := hosts[strings.ToLower(entry)]; ok {
			return Rule{}, fmt.Errorf("%s is a name of network.hosts, which only tcp:// rules use: allow it with its "+
				"ports, such as \"tcp://%s:443\"", entry, entry)
		}
		if err := checkName(entry); err != nil {
			return Rule{}, err
		}
		return Rule{Text: entry, name: strings.ToLower(entry), ports: webPorts}, nil
	}
	// IPv6 address rules are not supported yet: without brackets, the last
	// colon of an address would be read as the start of its ports.
	if strings.Count(target, ":") > 1 || strings.Contains(target, "[") {
		return Rule{}, fmt.Errorf("%q: IPv6 address rules are not supported yet; allow the host by name", entry)
	}
	host, portsText, hasPorts := cutLast(target, ":")
	rule := Rule{Text: entry}
	if hasPorts {
		ports, err := parsePorts(portsText)
		if err != nil {
			return Rule{}, err
		}
		rule.ports = []portRange{ports}
	}
	if prefix, err := netip.ParsePrefix(host); err == nil {
		rule.prefix = prefix.Masked()
		return rule, nil
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		rule.prefix = netip.PrefixFrom(addr, addr.BitLen())
		return rule, nil
	}
	// A name for a machine means its address; it may be a short name or use
	// characters a DNS name cannot, so it is looked up before checkName.
	if addr, ok := hosts[strings.ToLower(host)]; ok {
		rule.prefix = netip.PrefixFrom(addr, addr.BitLen())
		return rule, nil
	}
	if err := checkName(host); err != nil {
		return Rule{}, err
	}
	rule.name = strings.ToLower(host)
	return rule, nil
}

// cutLast splits s around the last sep, reporting whether sep was found.
func cutLast(s, sep string) (before, after string, found bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return s, "", false
}

// parsePorts parses "22" or "5000-5010".
func parsePorts(text string) (portRange, error) {
	firstText, lastText, isRange := strings.Cut(text, "-")
	first, err := strconv.ParseUint(firstText, 10, 16)
	if err != nil || first == 0 {
		return portRange{}, fmt.Errorf("bad port %q", text)
	}
	last := first
	if isRange {
		if last, err = strconv.ParseUint(lastText, 10, 16); err != nil || last < first {
			return portRange{}, fmt.Errorf("bad port range %q", text)
		}
	}
	return portRange{uint16(first), uint16(last)}, nil
}

// checkName accepts a DNS name, optionally starting with "*." for its
// subdomains.
func checkName(name string) error {
	labels := strings.Split(strings.TrimPrefix(name, "*."), ".")
	if len(labels) < 2 {
		return fmt.Errorf("%q is not a full host name", name)
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return fmt.Errorf("%q is not a valid host name", name)
		}
		for _, c := range label {
			if !isNameChar(c) {
				return fmt.Errorf("%q is not a valid host name", name)
			}
		}
	}
	return nil
}

// isNameChar reports whether c may appear in a host name label.
func isNameChar(c rune) bool {
	return c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// allowsPort reports whether the rule covers port.
func (r Rule) allowsPort(port uint16) bool {
	if len(r.ports) == 0 {
		return true
	}
	for _, p := range r.ports {
		if port >= p.first && port <= p.last {
			return true
		}
	}
	return false
}

// matchesName reports whether a name rule covers name.
func (r Rule) matchesName(name string) bool {
	if r.name == "" {
		return false
	}
	name = normalizeName(name)
	if suffix, ok := strings.CutPrefix(r.name, "*"); ok {
		return strings.HasSuffix(name, suffix)
	}
	return name == r.name
}

// normalizeName lower-cases a name and removes a trailing dot.
func normalizeName(name string) string {
	return strings.TrimSuffix(strings.ToLower(name), ".")
}

// matchAddress returns the first rule that allows addr and port by address
// alone: "*" for a public address, or an address or subnet rule.
func matchAddress(rules []Rule, addr netip.Addr, port uint16) (Rule, bool) {
	for _, r := range rules {
		if r.all && isPublic(addr) && !onHostNetwork(addr) ||
			r.prefix.IsValid() && r.allowsPort(port) && r.prefix.Contains(addr) {
			return r, true
		}
	}
	return Rule{}, false
}

// localRanges are the ranges, besides those the netip methods in isPublic
// recognize, that "*" does not cover.
var localRanges = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // "this network"
	netip.MustParsePrefix("100.64.0.0/10"), // shared address space: carrier NAT, VPNs such as Tailscale
	netip.MustParsePrefix("240.0.0.0/4"),   // reserved, and the broadcast address
}

// isPublic reports whether "*" covers addr. The host itself, the local
// networks and a cloud server's metadata endpoint (169.254.169.254) are not
// covered: only a rule that names them reaches them.
func isPublic(addr netip.Addr) bool {
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() ||
		addr.IsMulticast() {
		return false
	}
	for _, prefix := range localRanges {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

// hostNetworks are the networks of the host's own interfaces, which "*"
// does not cover: a public address of the host, or a global IPv6 network of
// the LAN, reaches the host's and the LAN's services, not the internet. A
// test replaces it.
var hostNetworks = interfaceNetworks

// interfaceNetworks returns the networks of the host's interfaces.
func interfaceNetworks() []netip.Prefix {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var networks []netip.Prefix
	for _, a := range addrs {
		if ipNet, ok := a.(*net.IPNet); ok {
			if prefix, err := netip.ParsePrefix(ipNet.String()); err == nil {
				networks = append(networks, prefix.Masked())
			}
		}
	}
	return networks
}

// onHostNetwork reports whether addr is on one of the host's networks.
func onHostNetwork(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, network := range hostNetworks() {
		if network.Contains(addr) {
			return true
		}
	}
	return false
}

// hasAll reports whether the rules contain "*".
func hasAll(rules []Rule) bool {
	for _, r := range rules {
		if r.all {
			return true
		}
	}
	return false
}

// matchName returns the first name rule that allows name and port.
func matchName(rules []Rule, name string, port uint16) (Rule, bool) {
	for _, r := range rules {
		if r.allowsPort(port) && r.matchesName(name) {
			return r, true
		}
	}
	return Rule{}, false
}

// AllowsName reports whether the guest may resolve name: some rule names it
// (on any port), or "*" allows everything. Refusing other names keeps DNS from
// becoming a way to send data out. Service records of an allowed name, such as
// _http._tcp.archive.ubuntu.com, which apt asks for, count as that name.
func AllowsName(rules []Rule, name string) bool {
	name = withoutServiceLabels(normalizeName(name))
	for _, r := range rules {
		if r.all && !localName(name) || r.matchesName(name) {
			return true
		}
	}
	return false
}

// localSuffixes are the domains that name machines on a local network, not on
// the internet: "*" does not resolve them, so the VM cannot even learn which
// local names exist; a rule that names one still does.
var localSuffixes = []string{".local", ".lan", ".home.arpa", ".internal", ".localhost", ".localdomain", ".caspian"}

// localName reports whether name is local only: a single label, such as a
// LAN's printer, or under one of localSuffixes.
func localName(name string) bool {
	if !strings.Contains(name, ".") || name == "localhost" {
		return true
	}
	for _, suffix := range localSuffixes {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// withoutServiceLabels removes the leading labels that start with an
// underscore, as in the names of SRV records.
func withoutServiceLabels(name string) string {
	for strings.HasPrefix(name, "_") {
		_, rest, found := strings.Cut(name, ".")
		if !found {
			return name
		}
		name = rest
	}
	return name
}
