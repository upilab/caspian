// Tests for the table of names the guest resolved.
//
// These tests need no VM. They check that the table drops the oldest address past its bound.
package network

import (
	"net/netip"
	"testing"
)

func TestNameTableDropsTheOldestAddress(t *testing.T) {
	names := NewNameTable()
	first := netip.MustParseAddr("10.0.0.1")
	names.Record("first.example", []netip.Addr{first})
	for i := range maxAddresses {
		names.Record("x.example", []netip.Addr{netip.AddrFrom4([4]byte{11, byte(i >> 16), byte(i >> 8), byte(i)})})
	}
	if names.Resolved("first.example", first) {
		t.Error("the oldest address is dropped past the bound")
	}
}
