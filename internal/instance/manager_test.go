// Tests for the manager's view of the instances on this machine.
//
// These tests need no VM. They check that `caspian status` compares an instance whose declaration is
// gone with caspian.yaml, and that it takes from a guest's answer only what can be true.
package instance

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"caspian/internal/protocol"
	"caspian/internal/state"
)

// TestStatusTakesAGuestsUsage checks what status takes from a guest's answer: what the guest
// occupies as the memory balance counts it, its load as a share of its vCPUs, and its disks; and
// that numbers which cannot be true are refused or bounded, since the guest is untrusted.
func TestStatusTakesAGuestsUsage(t *testing.T) {
	const gb = int64(1) << 30
	s := Status{CPU: 4, Memory: 8 * gb, Has: 4 * gb}
	s.setUsage(protocol.GuestStats{
		MemoryTotal: 8*gb - gb/2, MemoryUsed: gb, MemoryBalloon: 4 * gb, Load: [3]float64{2, 1, 0.5},
		Disks: map[string][2]int64{"/": {1, 10}, "/work": {20, 10}, "/other": {1, 2}},
	})
	if !s.Usage || s.Occupied != gb+gb/2 {
		t.Errorf("usage %v, occupied %d: want the guest's use and its kernel's share, %d", s.Usage, s.Occupied, gb+gb/2)
	}
	if s.LoadPercent() != 50 || s.OccupiedPercent() != 37 {
		t.Errorf("load %d %%, occupied %d %%: want 50 and 37", s.LoadPercent(), s.OccupiedPercent())
	}
	if _, found := s.Disks["/work"]; len(s.Disks) != 1 || found {
		t.Errorf("disks %v: want only /, since /work uses more than it has and /other is not asked for", s.Disks)
	}

	// Loads that cannot be true: negative, not a number, and beyond any machine.
	s = Status{CPU: 4, Memory: 8 * gb, Has: 4 * gb}
	s.setUsage(protocol.GuestStats{MemoryTotal: 7 * gb, MemoryUsed: gb, Load: [3]float64{-1, math.NaN(), 1e12}})
	if s.Load != [3]float64{0, 0, maxLoad} {
		t.Errorf("load %v: want 0, 0 and the bound", s.Load)
	}

	// Memory numbers that cannot be true leave the instance without a usage.
	for name, stats := range map[string]protocol.GuestStats{
		"more than its recommended memory": {MemoryTotal: 9 * gb, MemoryUsed: gb},
		"more used than it has":            {MemoryTotal: 7 * gb, MemoryUsed: 8 * gb},
		"nothing":                          {},
	} {
		s = Status{CPU: 4, Memory: 8 * gb, Has: 4 * gb}
		s.setUsage(stats)
		if s.Usage {
			t.Errorf("%s: taken as a usage", name)
		}
	}

	// What a guest moved to its swap is taken beside what it occupies, when it can be true.
	s = Status{CPU: 4, Memory: 8 * gb, Has: 4 * gb}
	s.setUsage(protocol.GuestStats{MemoryTotal: 7 * gb, MemoryUsed: 3 * gb, MemorySwap: gb})
	if s.Occupied != 4*gb || s.Swapped != gb {
		t.Errorf("occupied %d, swapped %d: want 4 GB and 1 GB", s.Occupied, s.Swapped)
	}
	s.setUsage(protocol.GuestStats{MemoryTotal: 7 * gb, MemoryUsed: 3 * gb, MemorySwap: 9 * gb})
	if s.Swapped != 0 {
		t.Errorf("a swap larger than the recommended memory is taken: %d", s.Swapped)
	}

	// An instance that occupies more than it has now, while it takes memory back, shows full.
	s = Status{CPU: 4, Memory: 8 * gb, Has: gb}
	s.setUsage(protocol.GuestStats{MemoryTotal: 7 * gb, MemoryUsed: 3 * gb})
	if s.OccupiedPercent() != 100 {
		t.Errorf("occupied %d %%: want 100", s.OccupiedPercent())
	}
}

// TestStatusOfAnUndeclaredInstance checks that status compares an instance that no
// file declares any more with its project's caspian.yaml, as the tolerant
// commands do.
func TestStatusOfAnUndeclaredInstance(t *testing.T) {
	user := t.TempDir()
	home := state.Home{User: user, Dir: filepath.Join(user, ".caspian")}
	paths := state.Paths{State: filepath.Join(user, "state"), Run: filepath.Join(user, "run")}
	setup := filepath.Join(user, "project1")
	for path, content := range map[string]string{
		filepath.Join(home.Dir, "orgs", "organization1", "org.yaml"): "",
		filepath.Join(setup, "caspian.yaml"): "project:\n  org: organization1\n  name: project1\n" +
			"  image: \"project1:2\"\n  containerfile: ./Containerfile\n",
		filepath.Join(paths.State, "organization1", "project1", "old",
			recordFile): `{"org": "organization1", "project": "project1", ` +
			`"name": "old", "image": "organization1/project1:1", "setup_dir": "` + setup + `"}`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	statuses, err := AllStatuses(home, paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 1 || !statuses[0].Behind || statuses[0].Current != "2" {
		t.Errorf("the instance is behind its project's version 2: %+v", statuses)
	}
}
