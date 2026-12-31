// The balance for a running sandbox that runs low on memory.
//
// Between a start and a stop, a sandbox can fill the memory it was given while other sandboxes
// hold memory that they do not use. The sandbox's own process looks at it and, when it is low,
// balances as a stop does. The calculation, the lock and the steps are those of a start and a stop:
// only the moment is new.
//
// Key responsibilities:
//
//   - [Low] says when a sandbox is low.
//   - [Rebalance] balances the running sandboxes for one that is low, and writes it to that
//     sandbox's [LogFile].

package scheduler

import (
	"context"
	"fmt"
)

// Low reports whether a running sandbox is short of memory that a balance can give it: it has
// less than the balance's margin above what it occupies, and its balloon holds memory.
func Low(has, occupied, recommended int64) bool {
	return has+overTolerance < recommended && has-occupied < balanceMargin
}

// Rebalance balances the memory of the running sandboxes for the one in runDir, which is low.
// The sandboxes that get less free their memory first, so that the sandboxes together stay
// within the limit, and then the others are given theirs. It returns what the sandbox in runDir
// is given now. When the others do not free their memory in time, nothing changes, and neither
// when a balance has nothing for the sandbox.
func Rebalance(ctx context.Context, run, runDir string, limit int64, attach Attach) (int64, error) {
	if err := RequireLimit(limit); err != nil {
		return 0, err
	}
	unlock, err := lockRun(run)
	if err != nil {
		return 0, err
	}
	defer unlock()
	members, err := observeAll(run, "", attach, false)
	if err != nil {
		return 0, err
	}
	shares, _ := balance(limit, members, nil)
	low, total := -1, int64(0)
	for i, m := range members {
		total += shares[i]
		if m.record.Dir == runDir {
			low = i
		}
	}
	if low < 0 {
		return 0, fmt.Errorf("no sandbox runs in %s", runDir)
	}
	// Nothing changes when the low sandbox would get no more than it has, or when the sandboxes
	// occupy more than the limit together. A start or a stop gives each sandbox what it occupies
	// even then, once; this balance would do it at every look, and move memory back and forth.
	if !Over(shares[low], members[low].has) || total > limit {
		return members[low].given, nil
	}
	// What the sandboxes have together once those that get less have freed it.
	room := int64(0)
	for i, m := range members {
		room += min(shares[i], m.has)
	}
	if err := take(ctx, members, shares, room); err != nil {
		return 0, err
	}
	give(members, shares)
	m := members[low]
	logLine(runDir, "%s was low: it occupies %s of the %s it had, and is given %s now", m.record.Name,
		Size(megabytes(m.occupied)*megabyte), Size(megabytes(m.has)*megabyte), Size(shares[low]))
	return shares[low], nil
}
