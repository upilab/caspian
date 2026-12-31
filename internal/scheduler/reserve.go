// The balance at a start and at a stop.
//
// The command that starts or stops a sandbox balances the memory of the running ones, while it
// holds the run folder's lock. It asks each guest what it occupies and each hypervisor what its
// sandbox has, calculates with [Balance], and sets what each sandbox is given. What a guest reports
// is untrusted: a false number changes only what the guest's own sandbox gets, and never past its
// recommended memory.
//
// Key responsibilities:
//
//   - A start: [Reserve] refuses a sandbox that does not fit, takes memory from the others, waits
//     until the new sandbox's minimum is free, and records the sandbox.
//   - A stop: [Release] removes the record and gives the others their memory.
//   - A sandbox that runs low between the two: [Rebalance], in low.go.
//   - What runs: observe reads one running sandbox, and [Over] says when one holds more than it
//     was given, which goes to its [LogFile].

package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"caspian/internal/protocol"
	"caspian/internal/vm"
)

// LogFile is the log of the balance in a sandbox's run folder: a line each time a balance finds
// that the sandbox holds more than it was given.
const LogFile = "memory.log"

// overTolerance is how much more than it was given a sandbox may have before it counts as
// holding more: a balloon's size is in whole MB.
const overTolerance = 16 << 20

// maxGuestStats bounds the guest's answer to STATS, which is a few hundred bytes.
const maxGuestStats = 64 << 10

// The waits of a balance. Tests shorten them.
var (
	// freeTimeout is how long a start waits for its minimum to be free.
	freeTimeout = 30 * time.Second
	// stallTime is how long the sandboxes may free nothing before a start gives up: a balloon
	// takes more than a GB each second, so one that does not move will not.
	stallTime = 3 * time.Second
	// settleTime is how long a sandbox that has more than it was given may stay so before it
	// counts as holding more: a balloon that is still filling moves within that time.
	settleTime = 2 * time.Second
	// stopsWait is how long a start waits for the sandboxes that are in the middle of their
	// stop; a stop takes about a second.
	stopsWait = 10 * time.Second
	// pollEvery is the time between two looks at the sandboxes' memory.
	pollEvery = 100 * time.Millisecond
	// guestTimeout bounds the guest's answer about what it occupies, which takes milliseconds.
	guestTimeout = 2 * time.Second
)

// Attach returns a running sandbox from its run folder, as a [vm.Backend] does.
type Attach func(runDir string) vm.Sandbox

// Over reports whether a sandbox has more memory than it was given: its balloon is still filling,
// its guest took memory back from the balloon, or its guest switched the balloon off.
func Over(has, given int64) bool {
	return has > given+overTolerance
}

// member is a running sandbox in a balance.
type member struct {
	record Sandbox
	// sandbox changes its memory; nil when nothing can, since its hypervisor does not
	// answer: it is still booting.
	sandbox vm.Sandbox
	// has is the memory it has now, and given what it was given, in bytes.
	has, given int64
	// occupied is what its guest says it occupies of its recommended memory, in bytes, or -1
	// when the guest did not answer or answered nonsense.
	occupied int64
}

// observe reads a running sandbox. With settle, it waits for a balloon that is still filling.
func observe(record Sandbox, attach Attach, settle bool) member {
	m := member{record: record, occupied: -1}
	sandbox := attach(record.Dir)
	has, given, err := sandbox.Memory()
	if err != nil {
		// No hypervisor answers: it counts what it was given at its start, or all its memory.
		m.has = record.Memory
		if record.Given > 0 {
			m.has = min(record.Given, record.Memory)
		}
		m.given = m.has
		return m
	}
	m.sandbox, m.has, m.given = sandbox, has, given
	if settle {
		m.has = settled(sandbox, has, given)
	}
	if occupied, err := askOccupied(sandbox, record.Memory); err == nil {
		m.occupied = occupied
	}
	return m
}

// settled returns what a sandbox has once its balloon stands still: it waits while the sandbox
// has more than it was given and that goes down.
func settled(sandbox vm.Sandbox, has, given int64) int64 {
	still := time.Now()
	for Over(has, given) && time.Since(still) < settleTime {
		time.Sleep(pollEvery)
		now, _, err := sandbox.Memory()
		if err != nil {
			break
		}
		if now < has {
			still = time.Now()
		}
		has = now
	}
	return has
}

// askOccupied asks a sandbox's guest what it needs of its recommended memory, in bytes: what it
// occupies, with what it moved to its swap.
func askOccupied(sandbox vm.Sandbox, recommended int64) (int64, error) {
	stats, err := AskStats(sandbox)
	if err != nil {
		return 0, err
	}
	return Needed(stats, recommended)
}

// AskStats asks a sandbox's guest for a sample of its resources. The answer is untrusted: it is
// read with a limit and a deadline, and its numbers are checked by who uses them.
func AskStats(sandbox vm.Sandbox) (protocol.GuestStats, error) {
	var stats protocol.GuestStats
	conn, err := sandbox.Dial(protocol.PortControl)
	if err != nil {
		return stats, err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(guestTimeout))
	if err := protocol.WriteCommand(conn, protocol.CommandStats); err != nil {
		return stats, err
	}
	return stats, json.NewDecoder(io.LimitReader(conn, maxGuestStats)).Decode(&stats)
}

// Occupied returns what a guest occupies of its recommended memory, in bytes, from its answer.
// The guest's total leaves out what its kernel keeps for itself, which counts as occupied. An
// answer that cannot be true is refused.
func Occupied(stats protocol.GuestStats, recommended int64) (int64, error) {
	if stats.MemoryTotal <= 0 || stats.MemoryTotal > recommended || stats.MemoryUsed < 0 ||
		stats.MemoryUsed > stats.MemoryTotal {
		return 0, errors.New("the guest's memory numbers cannot be true")
	}
	return recommended - stats.MemoryTotal + stats.MemoryUsed, nil
}

// Swapped returns what a guest moved to its swap, in bytes, from its answer: zero for a number
// that cannot be true, since a swap is never larger than the recommended memory.
func Swapped(stats protocol.GuestStats, recommended int64) int64 {
	if stats.MemorySwap < 0 || stats.MemorySwap > recommended {
		return 0
	}
	return stats.MemorySwap
}

// Needed returns what a guest needs of its recommended memory, in bytes, which is what a balance
// counts: what it occupies, and what it moved to its swap because it lacked memory. Without the
// swap in the count, a guest that swaps would look as if it had room, and would get no memory.
func Needed(stats protocol.GuestStats, recommended int64) (int64, error) {
	occupied, err := Occupied(stats, recommended)
	return occupied + Swapped(stats, recommended), err
}

// share is the member as the calculation takes it.
func (m member) share() Share {
	s := Share{Name: m.record.Name, Min: min(m.record.MemoryMin, m.record.Memory), Recommended: m.record.Memory}
	switch {
	case m.sandbox == nil:
		// Nothing changes its memory: it keeps what it has.
		s.Min, s.Recommended, s.Occupied = m.has, m.has, m.has
	case m.occupied < 0 || Over(m.has, m.given):
		// A guest that does not say what it occupies gives nothing, and a sandbox that holds
		// more than it was given counts at what it has.
		s.Min, s.Occupied = max(s.Min, min(m.has, s.Recommended)), max(m.occupied, 0)
	default:
		s.Occupied = m.occupied
	}
	return s
}

// observeAll reads every running sandbox but the one in runDir, and writes to the log of each
// that holds more than it was given.
func observeAll(run, runDir string, attach Attach, settle bool) ([]member, error) {
	running, err := Running(run)
	if err != nil {
		return nil, err
	}
	var members []member
	for _, record := range running {
		if record.Dir == runDir {
			continue
		}
		m := observe(record, attach, settle)
		if settle && m.sandbox != nil && Over(m.has, m.given) {
			logOver(m)
		}
		members = append(members, m)
	}
	return members, nil
}

// logOver writes to a sandbox's log that it holds more than it was given, so that the developer
// can find out later what happened.
func logOver(m member) {
	logLine(m.record.Dir, "%s holds %s, more than the %s it was given: its guest took memory back from the "+
		"balloon, or switched the balloon off", m.record.Name, Size(m.has), Size(m.given))
}

// logLine adds a line with the time to the balance's log in a sandbox's run folder.
func logLine(runDir, format string, values ...any) {
	f, err := os.OpenFile(filepath.Join(runDir, LogFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, "%s %s\n", time.Now().UTC().Format(time.RFC3339), fmt.Sprintf(format, values...))
}

// balance calculates what each member gets, and the new sandbox when there is one, which comes
// last in the shares.
func balance(limit int64, members []member, starting *Sandbox) (shares []int64, lacking int64) {
	var all []Share
	for _, m := range members {
		all = append(all, m.share())
	}
	if starting != nil {
		all = append(all, Share{Name: starting.Name, Min: min(starting.MemoryMin, starting.Memory),
			Recommended: starting.Memory, New: true})
	}
	return Balance(limit, all)
}

// fullError is the refusal of a start that lacks memory.
func fullError(s Sandbox, lacking, limit int64, members []member) error {
	full := &FullError{Need: fmt.Sprintf("%s needs at least %s (its memory_min)", s.Name, Size(s.MemoryMin)),
		Free: max(s.MemoryMin-lacking, 0), Limit: limit}
	for _, m := range members {
		full.Running = append(full.Running, Holding{Name: m.record.Name, Has: m.has, Occupied: m.occupied})
	}
	return full
}

// Reserve balances the memory for a new sandbox and records it in one step, under the run
// folder's lock, so two sandboxes started together run one after the other, and one sandbox
// cannot be started twice. It returns what the sandbox is given, which it boots with. The record
// holds the caller's PID until the sandbox's own process records itself. A sandbox that does not
// fit is refused with a *FullError, and the others keep their memory.
func Reserve(ctx context.Context, run, runDir string, limit int64, s Sandbox, attach Attach) (int64, error) {
	if err := RequireLimit(limit); err != nil {
		return 0, err
	}
	unlock, err := lockRun(run)
	if err != nil {
		return 0, err
	}
	defer unlock()
	if mine, err := Record(runDir); err == nil && Alive(mine.PID) {
		return 0, fmt.Errorf("%s is already starting or running", s.Name)
	}
	waitForStops(ctx, run, runDir)
	members, err := observeAll(run, runDir, attach, true)
	if err != nil {
		return 0, err
	}
	shares, lacking := balance(limit, members, &s)
	if lacking > 0 {
		return 0, fullError(s, lacking, limit, members)
	}
	if err := take(ctx, members, shares, limit-min(s.MemoryMin, s.Memory)); err != nil {
		return 0, err
	}
	give(members, shares)
	s.Given = shares[len(members)]
	return s.Given, Register(runDir, s)
}

// Release removes a sandbox's record and gives the other sandboxes their memory, under the run
// folder's lock. Without a limit it only removes the record.
func Release(run, runDir string, limit int64, attach Attach) {
	// The record goes before the wait for the lock: a start that holds the lock then sees that
	// this sandbox's memory is free, and does not wait for it (see waitForStops).
	Unregister(runDir)
	unlock, err := lockRun(run)
	if err != nil {
		return
	}
	defer unlock()
	if limit <= 0 {
		return
	}
	members, err := observeAll(run, runDir, attach, true)
	if err != nil {
		return
	}
	shares, _ := balance(limit, members, nil)
	for i, m := range members {
		if m.sandbox != nil && shares[i] != m.given {
			_ = m.sandbox.GiveMemory(shares[i])
		}
	}
}

// waitForStops waits, for a while, until no other sandbox is in the middle of its stop: such a
// sandbox still has its record and its memory, which is free a moment later. The caller holds
// the run folder's lock; a sandbox that stops removes its record without it (see Release).
func waitForStops(ctx context.Context, run, runDir string) {
	deadline := time.Now().Add(stopsWait)
	for time.Now().Before(deadline) {
		running, err := Running(run)
		if err != nil {
			return
		}
		stopping := false
		for _, s := range running {
			stopping = stopping || (s.Stopping && s.Dir != runDir)
		}
		if !stopping {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pollEvery):
		}
	}
}

// take sets the memory of the members that get less than they were given, and waits until the
// members together have no more than room. When they do not free it in time, it puts their
// memory back and fails.
func take(ctx context.Context, members []member, shares []int64, room int64) error {
	back := func() {
		for i, m := range members {
			if m.sandbox != nil && shares[i] < m.given {
				_ = m.sandbox.GiveMemory(m.given)
			}
		}
	}
	for i, m := range members {
		if m.sandbox == nil || shares[i] >= m.given {
			continue
		}
		if err := m.sandbox.GiveMemory(shares[i]); err != nil {
			// A sandbox that ended meanwhile gives all its memory.
			if !Alive(m.record.PID) {
				continue
			}
			back()
			return fmt.Errorf("take memory from %s: %w", m.record.Name, err)
		}
	}
	start, still, last := time.Now(), time.Now(), int64(-1)
	for {
		have := int64(0)
		for _, m := range members {
			has := m.has
			if m.sandbox != nil {
				if now, _, err := m.sandbox.Memory(); err == nil {
					has = now
				} else if !Alive(m.record.PID) {
					has = 0 // it ended meanwhile
				}
			}
			have += has
		}
		// A sandbox may have a little more than it was given without holding more.
		if have <= room+overTolerance*int64(len(members)) {
			return nil
		}
		if last < 0 || have < last {
			still = time.Now()
		}
		last = have
		if time.Since(start) > freeTimeout || time.Since(still) > stallTime {
			back()
			return fmt.Errorf("the running VMs did not free %s in time: they have %s, and this start leaves "+
				"them %s", Size(megabytes(have-room)*megabyte), Size(megabytes(have)*megabyte), Size(room))
		}
		select {
		case <-ctx.Done():
			back()
			return ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

// give sets the memory of the members that get more than they were given, which is immediate.
func give(members []member, shares []int64) {
	for i, m := range members {
		if m.sandbox != nil && shares[i] > m.given {
			_ = m.sandbox.GiveMemory(shares[i])
		}
	}
}
