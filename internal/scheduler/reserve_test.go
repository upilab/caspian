// Tests for the balance at a start and at a stop, with sandboxes that this file fakes.
//
// These tests need no VM. A fake sandbox answers as Cloud Hypervisor and as a guest do, and can
// lie, stay silent or keep its memory, as an untrusted guest can.
package scheduler

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"caspian/internal/protocol"
	"caspian/internal/vm"
)

// kernelKeeps is what a fake guest's kernel keeps of its recommended memory, which the guest's
// total leaves out.
const kernelKeeps = 512 << 20

// fakeSandbox is a running sandbox: its hypervisor's numbers and its guest's answer.
type fakeSandbox struct {
	vm.Sandbox
	// size is its recommended memory; has and given are what Memory answers.
	size, has, given int64
	// occupied is what the guest occupies of its recommended memory; silent makes the guest
	// not answer, and nonsense makes it answer numbers that cannot be true.
	// swapped is what the guest moved to its swap.
	occupied, swapped int64
	silent, nonsense  bool
	// noAPI makes the hypervisor not answer, and stuck makes the balloon not follow.
	noAPI, stuck bool
}

func (f *fakeSandbox) Memory() (has, given int64, err error) {
	if f.noAPI {
		return 0, 0, errors.New("no API socket")
	}
	return f.has, f.given, nil
}

func (f *fakeSandbox) GiveMemory(bytes int64) error {
	f.given = bytes
	if !f.stuck {
		f.has = bytes
	}
	return nil
}

// Dial answers STATS as the guest's control channel does.
func (f *fakeSandbox) Dial(uint32) (net.Conn, error) {
	if f.silent {
		return nil, errors.New("the guest does not answer")
	}
	host, guest := net.Pipe()
	go func() {
		defer func() { _ = guest.Close() }()
		if _, err := bufio.NewReader(guest).ReadString('\n'); err != nil {
			return
		}
		stats := protocol.GuestStats{MemoryTotal: f.size - kernelKeeps, MemoryUsed: f.occupied - kernelKeeps,
			MemorySwap: f.swapped}
		if f.nonsense {
			stats.MemoryUsed = 1 << 50
		}
		_ = json.NewEncoder(guest).Encode(stats)
	}()
	return host, nil
}

// world is a run folder with fake sandboxes that run.
type world struct {
	t         *testing.T
	run       string
	sandboxes map[string]*fakeSandbox
}

// newWorld makes an empty run folder, and shortens the waits of a balance.
func newWorld(t *testing.T) *world {
	savedStall, savedSettle, savedPoll := stallTime, settleTime, pollEvery
	t.Cleanup(func() { stallTime, settleTime, pollEvery = savedStall, savedSettle, savedPoll })
	stallTime, settleTime, pollEvery = 60*time.Millisecond, 40*time.Millisecond, 5*time.Millisecond
	return &world{t: t, run: t.TempDir(), sandboxes: map[string]*fakeSandbox{}}
}

func (w *world) dir(name string) string {
	return filepath.Join(w.run, "organization1", "project1", name)
}

func (w *world) attach(runDir string) vm.Sandbox {
	if s, ok := w.sandboxes[runDir]; ok {
		return s
	}
	return &fakeSandbox{noAPI: true}
}

// running adds a running sandbox with its record: it has all its recommended memory.
func (w *world) running(name string, minimum, recommended, occupied int64) *fakeSandbox {
	w.t.Helper()
	s := &fakeSandbox{size: recommended, has: recommended, given: recommended, occupied: occupied}
	w.sandboxes[w.dir(name)] = s
	record := Sandbox{Name: name, PID: os.Getpid(), Memory: recommended, MemoryMin: minimum}
	if err := Register(w.dir(name), record); err != nil {
		w.t.Fatal(err)
	}
	return s
}

// reserve starts a sandbox, as a command does.
func (w *world) reserve(limit int64, name string, minimum, recommended int64) (int64, error) {
	return Reserve(context.Background(), w.run, w.dir(name), limit,
		Sandbox{Name: name, PID: os.Getpid(), Memory: recommended, MemoryMin: minimum}, w.attach)
}

func TestReserveTakesMemoryAndReleaseGivesItBack(t *testing.T) {
	w := newWorld(t)
	main := w.running("main", 4*gb, 24*gb, 10*gb)
	// The example of balance_test.go: main occupies 10 GB when instance1 starts.
	given, err := w.reserve(24*gb, "instance1", 1*gb, 2*gb)
	if err != nil || given != 2*gb || main.given != 22*gb {
		t.Fatalf("instance1 is given %d and main %d, want 2 GB and 22 GB: %v", given>>20, main.given>>20, err)
	}
	record, err := Record(w.dir("instance1"))
	if err != nil || record.Given != 2*gb || record.MemoryMin != 1*gb || record.Memory != 2*gb {
		t.Errorf("the record of instance1 holds what it was given: %+v %v", record, err)
	}
	if _, err := w.reserve(64*gb, "instance1", 1*gb, 2*gb); err == nil ||
		!strings.Contains(err.Error(), "already starting or running") {
		t.Errorf("the same sandbox twice: %v", err)
	}
	// A second start sees the first, which still boots: no hypervisor answers for it, and it
	// counts what it was given.
	given, err = w.reserve(24*gb, "instance2", 1*gb, 16*gb)
	if err != nil || given+main.given+2*gb != 24*gb || main.given < 11*gb {
		t.Errorf("instance2 is given %d MB and main %d MB, which with instance1's 2 GB make the limit: %v",
			given>>20, main.given>>20, err)
	}
	Release(w.run, w.dir("instance1"), 24*gb, w.attach)
	Release(w.run, w.dir("instance2"), 24*gb, w.attach)
	if main.given != 24*gb {
		t.Errorf("after both stopped, main is given %d MB, want its 24 GB", main.given>>20)
	}
	if running, _ := Running(w.run); len(running) != 1 {
		t.Errorf("only main's record is left: %v", running)
	}
}

func TestReserveRefusesAndChangesNothing(t *testing.T) {
	w := newWorld(t)
	main := w.running("main", 4*gb, 8*gb, 7*gb)
	// main occupies 7 GB and keeps them, so 1 GB is left under 8 GB.
	_, err := w.reserve(8*gb, "instance1", 2*gb, 2*gb)
	var full *FullError
	want := "instance1 needs at least 2GB (its memory_min), but only 1GB of limits.memory (8GB) is free or can be " +
		"freed. Running now:\n  main  has 8GB, occupies 7GB"
	if !errors.As(err, &full) || err.Error() != want {
		t.Errorf("got  %v\nwant %s", err, want)
	}
	if main.given != 8*gb {
		t.Errorf("a refused start leaves main its memory: %d MB", main.given>>20)
	}
	if _, err := Record(w.dir("instance1")); err == nil {
		t.Error("a refused start leaves no record")
	}
	if _, err := w.reserve(0, "instance1", 2*gb, 2*gb); err == nil || !strings.Contains(err.Error(), "limits.memory") {
		t.Errorf("without a limit nothing starts: %v", err)
	}
}

// A guest's numbers are untrusted: a lie changes only what its own sandbox gets, and never
// harms another sandbox or passes its recommended memory.
func TestAGuestThatLiesHarmsOnlyItself(t *testing.T) {
	for name, test := range map[string]struct {
		lie        func(*fakeSandbox)
		liarGiven  int64 // what the liar is given after the start
		startGiven int64 // what the new sandbox is given; 0 when it is refused
	}{
		// It claims to occupy nothing: it may be left its minimum alone. Here the limit has room,
		// so it gets its part of what is left, like the others.
		"too little": {func(f *fakeSandbox) { f.occupied = kernelKeeps }, 5 * gb, 2 * gb},
		// It claims to occupy everything: it keeps its recommended memory, as a full VM does.
		"too much": {func(f *fakeSandbox) { f.occupied = 8 * gb }, 8 * gb, 0},
		"nonsense": {func(f *fakeSandbox) { f.nonsense = true }, 8 * gb, 0},
		"silent":   {func(f *fakeSandbox) { f.silent = true }, 8 * gb, 0},
	} {
		w := newWorld(t)
		liar := w.running("liar", 2*gb, 8*gb, 6*gb)
		honest := w.running("honest", 1*gb, 4*gb, 2*gb)
		test.lie(liar)
		given, err := w.reserve(11*gb, "instance1", 2*gb, 2*gb)
		if given != test.startGiven || liar.given != test.liarGiven {
			t.Errorf("%s: the liar is given %d MB and the start %d MB, want %d and %d: %v", name, liar.given>>20,
				given>>20, test.liarGiven>>20, test.startGiven>>20, err)
		}
		if liar.given > 8*gb || honest.given < 2*gb {
			t.Errorf("%s: the liar passed its recommended memory (%d MB), or the honest sandbox lost what it "+
				"occupies (%d MB)", name, liar.given>>20, honest.given>>20)
		}
	}
}

func TestASandboxThatDoesNotFreeItsMemory(t *testing.T) {
	w := newWorld(t)
	main := w.running("main", 2*gb, 8*gb, 3*gb)
	// Its balloon does not follow, as when root in the VM switched it off.
	main.stuck = true
	start := time.Now()
	_, err := w.reserve(8*gb, "instance1", 2*gb, 2*gb)
	if want := "the running VMs did not free 2GB in time: they have 8GB, and this start leaves them 6GB"; err == nil ||
		!strings.Contains(err.Error(), want) {
		t.Errorf("a start whose memory is not freed is refused: %v", err)
	}
	if main.given != 8*gb {
		t.Errorf("main's memory is put back: it is given %d MB", main.given>>20)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("the start gave up after %s, want the stall time", time.Since(start))
	}
	if _, err := Record(w.dir("instance1")); err == nil {
		t.Error("the refused start leaves no record")
	}
}

func TestASandboxThatHoldsMoreThanItWasGiven(t *testing.T) {
	w := newWorld(t)
	main := w.running("main", 2*gb, 8*gb, 3*gb)
	// It was given 4 GB and took back 2 GB from its balloon.
	main.given, main.has = 4*gb, 6*gb
	if !Over(main.has, main.given) || Over(4*gb+megabyte, 4*gb) {
		t.Error("Over is true for 2 GB more, and false for 1 MB more")
	}
	// It counts at what it has: 6 GB of 8 GB leave 2 GB, and a start that needs 3 GB is refused.
	if _, err := w.reserve(8*gb, "instance1", 3*gb, 3*gb); err == nil {
		t.Error("a sandbox that holds more than it was given counts at what it has")
	}
	given, err := w.reserve(8*gb, "instance1", 2*gb, 2*gb)
	if err != nil || given != 2*gb || main.given != 6*gb {
		t.Errorf("instance1 is given %d MB and main %d MB, want 2 GB and the 6 GB it has: %v", given>>20,
			main.given>>20, err)
	}
	// Each balance that found it wrote a line to its log.
	log, _ := os.ReadFile(filepath.Join(w.dir("main"), LogFile))
	if strings.Count(string(log), "main holds 6GB, more than the 4GB it was given") != 2 {
		t.Errorf("the log of main:\n%s", log)
	}
}

func TestSandboxesWhoseHypervisorDoesNotAnswer(t *testing.T) {
	w := newWorld(t)
	// It has just started: no API socket yet, and its record has only its memory.
	if err := Register(w.dir("new"), Sandbox{Name: "new", PID: os.Getpid(), Memory: 4 * gb}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.reserve(5*gb, "instance1", 2*gb, 2*gb); err == nil {
		t.Error("a sandbox without an API socket counts its whole memory")
	}
	given, err := w.reserve(6*gb, "instance1", 2*gb, 2*gb)
	if err != nil || given != 2*gb {
		t.Errorf("with room beside its whole memory, the start gets %d MB: %v", given>>20, err)
	}
}

// TestAStartWaitsForASandboxThatStops checks that a start beside a sandbox in the middle of its
// stop waits for that stop, and then gets the memory that the stop freed: a limit that fits
// one of the two at a time is enough for one after the other.
func TestAStartWaitsForASandboxThatStops(t *testing.T) {
	w := newWorld(t)
	main := w.running("main", 6*gb, 8*gb, 7*gb)
	MarkStopping(w.dir("main"))
	if record, err := Record(w.dir("main")); err != nil || !record.Stopping {
		t.Fatalf("the record of a sandbox that stops says so: %+v %v", record, err)
	}
	// Its process ends a moment later: its record goes first, without the run folder's lock,
	// which the start holds while it waits.
	go func() {
		time.Sleep(50 * time.Millisecond)
		delete(w.sandboxes, w.dir("main"))
		Release(w.run, w.dir("main"), 8*gb, w.attach)
	}()
	start := time.Now()
	given, err := w.reserve(8*gb, "instance1", 6*gb, 8*gb)
	if err != nil || given != 8*gb {
		t.Errorf("instance1 is given %d MB after main stopped, want its 8 GB: %v", given>>20, err)
	}
	if waited := time.Since(start); waited < 40*time.Millisecond || waited > 2*time.Second {
		t.Errorf("the start waited %s for the stop, want about 50 ms", waited)
	}
	if main.given != 8*gb {
		t.Errorf("nothing was taken from the sandbox that stopped: it was given %d MB", main.given>>20)
	}
}
