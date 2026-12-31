//go:build linux

// The guest side of vsock-only networking.
//
// The VM has no network card, only loopback and a dummy interface with the default route, so
// programs can connect to any address.
//
// Key responsibilities:
//
//   - Interfaces: the dummy interface with the guest's address and the default route.
//   - Redirect: nftables, programmed through netlink, sends every outgoing TCP connection and
//     every DNS query to the stub in this program, which hands them to the host over vsock.
//   - DNS: resolv.conf points at the stub, also in images that link it to systemd-resolved.

package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/google/nftables"
	"github.com/google/nftables/binaryutil"
	"github.com/google/nftables/expr"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// Addresses and ports of the guest's network setup.
const (
	dummyName = "caspian0"
	// dummyAddr is the guest's own address; it only has to exist, since all
	// traffic is redirected before it would leave.
	dummyAddr = "10.0.2.15/24"
	// dnsServer is the server written to resolv.conf. Any address works:
	// queries to every server are redirected to the stub.
	dnsServer = "10.0.2.3"
	// Local ports of the stub.
	stubTCPPort = 10000
	stubDNSPort = 10053
)

// setupNetwork creates the dummy interface with the default route, installs
// the redirect rules and points resolv.conf at a DNS server.
func setupNetwork() error {
	if err := createDummy(); err != nil {
		return err
	}
	if err := installRedirect(); err != nil {
		return err
	}
	return writeResolvConf("/etc/resolv.conf")
}

// createDummy adds the dummy interface, gives it the guest's address and
// routes every destination through it.
func createDummy() error {
	attrs := netlink.NewLinkAttrs()
	attrs.Name = dummyName
	dummy := &netlink.Dummy{LinkAttrs: attrs}
	if err := netlink.LinkAdd(dummy); err != nil {
		return fmt.Errorf("add %s: %w", dummyName, err)
	}
	addr, err := netlink.ParseAddr(dummyAddr)
	if err != nil {
		return err
	}
	if err := netlink.AddrAdd(dummy, addr); err != nil {
		return fmt.Errorf("address %s: %w", dummyAddr, err)
	}
	if err := netlink.LinkSetUp(dummy); err != nil {
		return fmt.Errorf("bring %s up: %w", dummyName, err)
	}
	route := &netlink.Route{LinkIndex: dummy.Attrs().Index, Scope: netlink.SCOPE_LINK,
		Dst: &net.IPNet{IP: net.IPv4zero, Mask: net.CIDRMask(0, 32)}}
	if err := netlink.RouteAdd(route); err != nil {
		return fmt.Errorf("default route: %w", err)
	}
	return nil
}

// installRedirect programs, in order, the rules of the "caspian" table's
// output chain:
//
//	udp dport 53 redirect to :10053   DNS to any server, loopback included
//	tcp dport 53 redirect to :10000   DNS over TCP, handled by the host
//	ip daddr 127.0.0.0/8 return       other loopback traffic stays local
//	tcp redirect to :10000            every other TCP connection
func installRedirect() error {
	conn, err := nftables.New()
	if err != nil {
		return err
	}
	table := conn.AddTable(&nftables.Table{Family: nftables.TableFamilyIPv4, Name: "caspian"})
	chain := conn.AddChain(&nftables.Chain{Name: "output", Table: table, Type: nftables.ChainTypeNAT,
		Hooknum: nftables.ChainHookOutput, Priority: nftables.ChainPriorityNATDest})
	rules := [][]expr.Any{
		concat(matchProtocol(unix.IPPROTO_UDP), matchDestPort(53), redirectTo(stubDNSPort)),
		concat(matchProtocol(unix.IPPROTO_TCP), matchDestPort(53), redirectTo(stubTCPPort)),
		concat(matchLoopbackDest(), []expr.Any{&expr.Verdict{Kind: expr.VerdictReturn}}),
		concat(matchProtocol(unix.IPPROTO_TCP), redirectTo(stubTCPPort)),
	}
	for _, exprs := range rules {
		conn.AddRule(&nftables.Rule{Table: table, Chain: chain, Exprs: exprs})
	}
	if err := conn.Flush(); err != nil {
		return fmt.Errorf("install nftables rules: %w", err)
	}
	return nil
}

// concat joins lists of nftables expressions into one rule.
func concat(parts ...[]expr.Any) []expr.Any {
	var all []expr.Any
	for _, p := range parts {
		all = append(all, p...)
	}
	return all
}

// matchProtocol matches packets of a transport protocol (TCP or UDP).
func matchProtocol(protocol byte) []expr.Any {
	return []expr.Any{
		&expr.Meta{Key: expr.MetaKeyL4PROTO, Register: 1},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{protocol}},
	}
}

// matchDestPort matches the destination port, which TCP and UDP both keep at
// offset 2 of their header.
func matchDestPort(port uint16) []expr.Any {
	return []expr.Any{
		&expr.Payload{DestRegister: 1, Base: expr.PayloadBaseTransportHeader, Offset: 2, Len: 2},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: binaryutil.BigEndian.PutUint16(port)},
	}
}

// matchLoopbackDest matches destinations in 127.0.0.0/8.
func matchLoopbackDest() []expr.Any {
	return []expr.Any{
		&expr.Payload{DestRegister: 1, Base: expr.PayloadBaseNetworkHeader, Offset: 16, Len: 4},
		&expr.Bitwise{SourceRegister: 1, DestRegister: 1, Len: 4, Mask: []byte{255, 0, 0, 0}, Xor: []byte{0, 0, 0, 0}},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{127, 0, 0, 0}},
	}
}

// redirectTo sends the packet to a local port of this machine.
func redirectTo(port uint16) []expr.Any {
	return []expr.Any{
		&expr.Immediate{Register: 1, Data: binaryutil.BigEndian.PutUint16(port)},
		&expr.Redir{RegisterProtoMin: 1},
	}
}

// writeResolvConf points the resolver at dnsServer. Ubuntu images link
// /etc/resolv.conf to a file of systemd-resolved under /run, which does not
// exist without systemd, so the link's target is written instead of the link.
func writeResolvConf(path string) error {
	if target, err := os.Readlink(path); err == nil {
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = target
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte("nameserver "+dnsServer+"\n"), 0o644)
}
