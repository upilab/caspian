// Tests for the balance of a sandbox that runs low, with the fake sandboxes of reserve_test.go.
package scheduler

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/protocol"
)

// shared adds a running sandbox that was given a part of its recommended memory.
func (w *world) shared(name string, minimum, recommended, given, occupied int64) *fakeSandbox {
	s := w.running(name, minimum, recommended, occupied)
	s.has, s.given = given, given
	return s
}

func TestLow(t *testing.T) {
	for _, c := range []struct {
		name                       string
		has, occupied, recommended int64
		want                       bool
	}{
		{"room above what it occupies", 12 * gb, 10 * gb, 16 * gb, false},
		{"less than the margin above what it occupies", 12 * gb, 11*gb + gb/2, 16 * gb, true},
		{"full, with all its recommended memory", 16 * gb, 16 * gb, 16 * gb, false},
		{"full, with a balloon of a few MB", 16*gb - 8<<20, 16 * gb, 16 * gb, false},
	} {
		if got := Low(c.has, c.occupied, c.recommended); got != c.want {
			t.Errorf("%s: low is %v, want %v", c.name, got, c.want)
		}
	}
}

// The developer's case: three sandboxes share the limit, one fills its share and two are idle.
func TestRebalanceGivesALowSandboxTheMemoryOfTheIdleOnes(t *testing.T) {
	w := newWorld(t)
	main := w.shared("main", 1*gb, 16*gb, 13*gb, 13*gb)
	idle1 := w.shared("instance1", 1*gb, 16*gb, 13*gb, 1*gb)
	idle2 := w.shared("instance2", 1*gb, 16*gb, 13*gb, 1*gb)
	given, err := Rebalance(context.Background(), w.run, w.dir("main"), 39*gb, w.attach)
	if err != nil || given != 16*gb || main.given != 16*gb {
		t.Fatalf("main is given %d MB, want its 16 GB: %v", given>>20, err)
	}
	if total := main.given + idle1.given + idle2.given; total != 39*gb || idle1.given != idle2.given {
		t.Errorf("the idle sandboxes share the rest of the limit: %d MB and %d MB", idle1.given>>20, idle2.given>>20)
	}
	log, _ := os.ReadFile(filepath.Join(w.dir("main"), LogFile))
	if !strings.Contains(string(log), "main was low: it occupies 13GB of the 13GB it had, and is given 16GB now") {
		t.Errorf("the log of main says what happened: %q", log)
	}
	if _, err := os.Stat(filepath.Join(w.dir("instance1"), LogFile)); err == nil {
		t.Error("a sandbox that gave memory has no log line")
	}
}

// A sandbox keeps what it occupies: a low one gets only a part of what is left above that.
func TestRebalanceLeavesTheOthersWhatTheyOccupy(t *testing.T) {
	w := newWorld(t)
	main := w.shared("main", 1*gb, 16*gb, 12*gb, 12*gb)
	busy := w.shared("instance1", 1*gb, 16*gb, 12*gb, 11*gb)
	given, err := Rebalance(context.Background(), w.run, w.dir("main"), 24*gb, w.attach)
	// The GB that instance1 does not occupy is the margin of both, in equal parts.
	if err != nil || given != 12*gb+gb/2 || main.given != given || busy.given != 11*gb+gb/2 {
		t.Errorf("main is given %d MB and instance1 %d MB, want 12.5 GB and 11.5 GB: %v",
			main.given>>20, busy.given>>20, err)
	}
}

// Under a limit that the sandboxes fill, a low one gets nothing and nothing moves: a guest that
// was left exactly what it occupies reports a little more than it has.
func TestRebalanceNeverPassesTheLimit(t *testing.T) {
	w := newWorld(t)
	main := w.shared("main", 2*gb, 8*gb, 7*gb, 7*gb+gb/4)
	other := w.shared("instance1", 1*gb, 2*gb, 1*gb, gb/2)
	given, err := Rebalance(context.Background(), w.run, w.dir("main"), 8*gb, w.attach)
	if err != nil || given != 7*gb || main.given != 7*gb || other.given != 1*gb {
		t.Errorf("nothing moves: main is given %d MB and instance1 %d MB, want 7 GB and 1 GB: %v",
			main.given>>20, other.given>>20, err)
	}
	if _, err := os.Stat(filepath.Join(w.dir("main"), LogFile)); err == nil {
		t.Error("a balance that changed nothing wrote to the log")
	}
}

// A sandbox that does not free its memory in time changes nothing.
func TestRebalanceWithASandboxThatDoesNotFreeItsMemory(t *testing.T) {
	w := newWorld(t)
	main := w.shared("main", 1*gb, 16*gb, 12*gb, 12*gb)
	idle := w.shared("instance1", 1*gb, 16*gb, 12*gb, 1*gb)
	idle.stuck = true
	if _, err := Rebalance(context.Background(), w.run, w.dir("main"), 24*gb, w.attach); err == nil ||
		!strings.Contains(err.Error(), "did not free") {
		t.Errorf("a sandbox that keeps its memory: %v", err)
	}
	if main.given != 12*gb || idle.given != 12*gb {
		t.Errorf("both keep what they were given: main %d MB, instance1 %d MB", main.given>>20, idle.given>>20)
	}
	if _, err := Rebalance(context.Background(), w.run, w.dir("main"), 0, w.attach); err == nil {
		t.Error("without a limit nothing balances")
	}
}

// A sandbox that swaps needs what it moved to its swap too: without that in the count it would
// look as if it had room.
func TestRebalanceCountsTheSwap(t *testing.T) {
	w := newWorld(t)
	main := w.shared("main", 1*gb, 16*gb, 8*gb, 6*gb)
	main.swapped = 4 * gb
	idle := w.shared("instance1", 1*gb, 16*gb, 8*gb, 1*gb)
	given, err := Rebalance(context.Background(), w.run, w.dir("main"), 16*gb, w.attach)
	// main needs 10 GB and instance1 1 GB; each takes its margin of 1 GB, and they split the 3 GB
	// that are left. Counted at the 6 GB it occupies, main would get 10.5 GB.
	if err != nil || given != 12*gb+gb/2 || idle.given != 3*gb+gb/2 {
		t.Errorf("main is given %d MB and instance1 %d MB, want 12.5 GB and 3.5 GB: %v", given>>20, idle.given>>20, err)
	}
	// A number that cannot be true counts as no swap.
	lie := protocol.GuestStats{MemoryTotal: 15 * gb, MemoryUsed: gb, MemorySwap: 17 * gb}
	if n, err := Needed(lie, 16*gb); err != nil || n != 2*gb {
		t.Errorf("a swap larger than the recommended memory: needed %d MB, %v", n>>20, err)
	}
}
