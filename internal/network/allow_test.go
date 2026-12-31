// Tests for parsing and matching allow rules.
//
// These tests need no VM. They check matching by name and by address, which names may be resolved,
// refused rules (IPv6 among them), that "*" covers only the public internet and resolves internet names only, and rules
// that name [hosts] entries.
package network

import (
	"net/netip"
	"strings"
	"testing"
)

// exampleRules has one rule of each kind.
var exampleRules = []string{"pypi.org", "*.npmjs.org", "tcp://git.organization1.example:22",
	"tcp://10.20.0.15:5000-5010", "tcp://10.20.0.0/24"}

func mustParse(t *testing.T, entries []string) []Rule {
	t.Helper()
	rules, err := ParseRules(entries, nil)
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func TestMatchName(t *testing.T) {
	rules := mustParse(t, exampleRules)
	cases := []struct {
		name string
		port uint16
		want bool
	}{
		{"pypi.org", 443, true},
		{"PyPI.org.", 80, true},
		{"pypi.org", 22, false},
		{"registry.npmjs.org", 443, true},
		{"npmjs.org", 443, false},
		{"evilnpmjs.org", 443, false},
		{"git.organization1.example", 22, true},
		{"git.organization1.example", 443, false},
		{"example.com", 443, false},
	}
	for _, c := range cases {
		if _, got := matchName(rules, c.name, c.port); got != c.want {
			t.Errorf("%s:%d: got %v, want %v", c.name, c.port, got, c.want)
		}
	}
}

func TestMatchAddress(t *testing.T) {
	rules := mustParse(t, exampleRules)
	cases := []struct {
		addr string
		port uint16
		want bool
	}{
		{"10.20.0.15", 5005, true},
		{"10.20.0.99", 1, true},
		{"10.20.1.1", 443, false},
		{"151.101.0.223", 443, false},
	}
	for _, c := range cases {
		if _, got := matchAddress(rules, netip.MustParseAddr(c.addr), c.port); got != c.want {
			t.Errorf("%s:%d: got %v, want %v", c.addr, c.port, got, c.want)
		}
	}
	all := mustParse(t, []string{"*"})
	if _, ok := matchAddress(all, netip.MustParseAddr("192.0.2.1"), 9); !ok {
		t.Error(`"*" must allow every destination`)
	}
}

func TestAllowsName(t *testing.T) {
	rules := mustParse(t, exampleRules)
	for name, want := range map[string]bool{"pypi.org": true, "x.npmjs.org": true, "git.organization1.example": true,
		"_https._tcp.pypi.org": true, "_x.leak.attacker.example": false, "leak.attacker.example": false} {
		if got := AllowsName(rules, name); got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
}

func TestParseRulesRejectsMistakes(t *testing.T) {
	for _, entry := range []string{"", "localhost", "tcp://10.0.0.1:0", "tcp://host.example:9-1",
		"tcp://host.example:http", "bad_name.example", "udp://10.0.0.1"} {
		if _, err := ParseRules([]string{entry}, nil); err == nil {
			t.Errorf("%q: want an error", entry)
		}
	}
}

func TestParseRulesRejectsIPv6(t *testing.T) {
	for _, rule := range []string{"tcp://2001:db8::1:22", "tcp://[2001:db8::5]:22", "tcp://2001:db8::/32"} {
		if _, err := parseRule(rule, nil); err == nil || !strings.Contains(err.Error(), "IPv6") {
			t.Errorf("%s: %v", rule, err)
		}
	}
}

func TestStarCoversOnlyThePublicInternet(t *testing.T) {
	rules, err := ParseRules([]string{"*", "tcp://10.20.0.0/24"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		addr string
		want bool
	}{
		{"1.1.1.1", true},
		{"140.82.121.4", true},
		{"10.20.0.5", true},        // named by the subnet rule
		{"10.1.2.3", false},        // private
		{"192.168.1.10", false},    // private
		{"172.16.0.1", false},      // private
		{"127.0.0.1", false},       // the host itself
		{"169.254.169.254", false}, // a cloud server's metadata endpoint
		{"100.100.1.1", false},     // shared address space (Tailscale)
		{"0.0.0.0", false},
		{"255.255.255.255", false},
		{"224.0.0.1", false},
	} {
		_, got := matchAddress(rules, netip.MustParseAddr(tc.addr), 5432)
		if got != tc.want {
			t.Errorf("%s: allowed %v, want %v", tc.addr, got, tc.want)
		}
	}
}

func TestAllResolvesInternetNamesOnly(t *testing.T) {
	all := mustParse(t, []string{"*"})
	named := mustParse(t, []string{"*", "homeassistant.local"})
	for name, want := range map[string]bool{
		"www.google.com":        true,
		"registry.npmjs.org.":   true,
		"homeassistant.local":   false,
		"nas.lan":               false,
		"printer.home.arpa":     false,
		"db.corp.internal":      false,
		"main.project1.caspian": false,
		"printer":               false, // a single label
		"localhost":             false,
	} {
		if got := AllowsName(all, name); got != want {
			t.Errorf("* resolves %s: %v, want %v", name, got, want)
		}
	}
	if !AllowsName(named, "homeassistant.local") {
		t.Error("a rule that names a local name still allows it")
	}
}

// TestRulesUseHostsNames checks that a tcp:// rule naming a [hosts] entry
// means its address: it matches connections to the address, with no name
// involved, and a name that is not in [hosts] stays a DNS name.
func TestRulesUseHostsNames(t *testing.T) {
	hosts := map[string]netip.Addr{"testbox": netip.MustParseAddr("192.168.1.22")}
	rules, err := ParseRules([]string{"tcp://TestBox:22", "tcp://other.example:22"}, hosts)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := matchAddress(rules, netip.MustParseAddr("192.168.1.22"), 22); !ok {
		t.Error("the address of a name for a machine is allowed on its port")
	}
	if _, ok := matchAddress(rules, netip.MustParseAddr("192.168.1.22"), 80); ok {
		t.Error("only the rule's port is allowed")
	}
	if _, ok := matchAddress(rules, netip.MustParseAddr("192.168.1.23"), 22); ok {
		t.Error("another address stays refused")
	}
	if _, ok := matchName(rules, "other.example", 22); !ok {
		t.Error("a name that is not in [hosts] stays a DNS name")
	}
	if _, ok := matchName(rules, "testbox", 22); ok {
		t.Error("a name for a machine is not matched as a DNS name")
	}
	// A plain rule would wait for a DNS lookup the VM never makes.
	_, err = ParseRules([]string{"TESTbox"}, hosts)
	if err == nil || !strings.Contains(err.Error(), "a name of network.hosts") ||
		!strings.Contains(err.Error(), `"tcp://TESTbox:443"`) {
		t.Errorf("a plain rule naming a name for a machine is refused with what to write: %v", err)
	}
}
