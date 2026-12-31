// The table of names the guest resolved.
//
// A connection to an address is matched to the name it was meant for through the names that
// resolved to it in the instance's DNS forwarder. The table is bounded, far beyond what real
// work resolves, and drops the oldest addresses first.
//
// Key responsibilities:
//
//   - Record: [NameTable.Record] notes the addresses a name resolved to; the table keeps at most
//     65536 addresses and 256 names for each.
//   - Lookup: [NameTable.Names] returns the names that resolved to an address, sorted, and
//     [NameTable.Resolved] reports whether one name did.

package network

import (
	"net/netip"
	"sort"
	"sync"
)

// NameTable remembers, for one instance, which names resolved to which
// addresses through the instance's DNS forwarder. It holds at most
// maxAddresses addresses, dropping the oldest first, and maxNamesPerAddress
// names for each, so a guest that resolves names without end cannot grow the
// host process's memory without end.
type NameTable struct {
	mu     sync.Mutex
	byAddr map[netip.Addr]map[string]bool
	// order lists the addresses in the order they were first recorded.
	order []netip.Addr
}

// Bounds of the table: far beyond what real work resolves.
const (
	maxAddresses       = 65536
	maxNamesPerAddress = 256
)

// NewNameTable returns an empty table.
func NewNameTable() *NameTable {
	return &NameTable{byAddr: map[netip.Addr]map[string]bool{}}
}

// Record notes that name resolved to addrs.
func (t *NameTable) Record(name string, addrs []netip.Addr) {
	name = normalizeName(name)
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, addr := range addrs {
		addr = addr.Unmap()
		if t.byAddr[addr] == nil {
			if len(t.order) >= maxAddresses {
				delete(t.byAddr, t.order[0])
				t.order = t.order[1:]
			}
			t.byAddr[addr] = map[string]bool{}
			t.order = append(t.order, addr)
		}
		if len(t.byAddr[addr]) < maxNamesPerAddress {
			t.byAddr[addr][name] = true
		}
	}
}

// Names returns the names that resolved to addr, sorted.
func (t *NameTable) Names(addr netip.Addr) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	names := make([]string, 0, len(t.byAddr[addr.Unmap()]))
	for name := range t.byAddr[addr.Unmap()] {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Resolved reports whether name resolved to addr.
func (t *NameTable) Resolved(name string, addr netip.Addr) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.byAddr[addr.Unmap()][normalizeName(name)]
}
