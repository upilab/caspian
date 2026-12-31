// Tests for reading the connection log and suggesting allow entries.
//
// These tests need no VM. They check the suggestions, that only host names are suggested and not
// the lookups the VM still makes for a [hosts] name, and how an event is written, on one line
// whatever the name.
package network

import (
	"net/netip"
	"strings"
	"testing"
)

func TestSuggest(t *testing.T) {
	events := []Event{
		{Kind: "dns", Decision: "blocked", Name: "example.org"},
		{Kind: "connection", Decision: "blocked", Name: "example.org", Address: "93.184.215.14", Port: 443},
		{Kind: "connection", Decision: "blocked", Name: "git.partner.example", Address: "10.1.1.1", Port: 22},
		{Kind: "connection", Decision: "blocked", Address: "10.20.0.5", Port: 5432},
		{Kind: "connection", Decision: "blocked", Name: "archive.ubuntu.com", Port: 80,
			Reason: "the placeholder of service gitlab was sent to another host"},
		{Kind: "connection", Decision: "allowed", Name: "pypi.org", Port: 443},
	}
	got := strings.Join(Suggest(events, nil), " ")
	want := "example.org tcp://git.partner.example:22 tcp://10.20.0.5:5432"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	var out strings.Builder
	if err := WriteSuggestion(&out, "project1", Suggest(events, nil)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "services:\n  project1:\n    network:\n      allow: "+
		`["example.org", "tcp://git.partner.example:22"`) {
		t.Errorf("suggestion: %s", out.String())
	}
}

// TestSuggestLeavesOutHostsNames checks that the DNS lookups the VM still
// makes for a [hosts] name (for an IPv6 address) are not suggested.
func TestSuggestLeavesOutHostsNames(t *testing.T) {
	events := []Event{
		{Kind: "dns", Decision: "blocked", Name: "lan-peer.local."},
		{Kind: "dns", Decision: "blocked", Name: "Board"},
		{Kind: "dns", Decision: "blocked", Name: "example.org"},
	}
	hosts := map[string]netip.Addr{
		"lan-peer.local": netip.MustParseAddr("10.0.0.1"), "board": netip.MustParseAddr("10.0.0.2"),
	}
	if got := strings.Join(Suggest(events, hosts), " "); got != "example.org" {
		t.Errorf("got %q, want only example.org", got)
	}
}

func TestFormatEvent(t *testing.T) {
	e, err := ParseEvent([]byte(`{"time":"2026-11-19T10:00:00Z","kind":"connection","decision":"allowed",` +
		`"name":"pypi.org","address":"151.101.0.223","port":443,"rule":"pypi.org"}`))
	if err != nil {
		t.Fatal(err)
	}
	line := FormatEvent(e)
	for _, part := range []string{"allowed", "pypi.org 151.101.0.223:443", "rule pypi.org"} {
		if !strings.Contains(line, part) {
			t.Errorf("%q lacks %q", line, part)
		}
	}
}

func TestSuggestionsAreHostNamesOnly(t *testing.T) {
	var events []Event
	for _, name := range []string{"tcp://0.0.0.0/0.", "*.", "evil\nline.example", "good.example."} {
		events = append(events, Event{Kind: "dns", Decision: "blocked", Name: name})
	}
	if got := Suggest(events, nil); len(got) != 1 || got[0] != "good.example." {
		t.Errorf("suggested %q", got)
	}
	if line := FormatEvent(Event{Kind: "dns", Decision: "blocked", Name: "a\nfake line"}); strings.Contains(line, "\n") {
		t.Errorf("a name broke the line: %q", line)
	}
}
