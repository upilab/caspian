// The calculation of the memory balance.
//
// A balance gives each running sandbox a part of limits.memory, between its minimum and its
// recommended memory. This file only calculates: it asks no guest and sets no balloon.
//
// Key responsibilities:
//
//   - The calculation: [Balance] gives every sandbox its share, step by step, or says how much memory a start lacks.

package scheduler

// balanceMargin is what a sandbox takes above what it occupies when there is room, so that it does
// not run short of memory just after a balance.
const balanceMargin = 1 << 30

// megabyte is the unit of a balance: every share is a whole number of MB, as a balloon's size is.
const megabyte = 1 << 20

// Share is one sandbox in a balance.
type Share struct {
	// Name is the sandbox's name, as in its record.
	Name string
	// Min is its minimum memory and Recommended its recommended memory, in bytes.
	Min, Recommended int64
	// Occupied is the memory its programs and its kernel use now, in bytes, without its file
	// cache; zero for a sandbox that has not started.
	Occupied int64
	// New marks a sandbox that is starting: it can be refused, a running one cannot.
	New bool
}

// Balance calculates what each sandbox gets of the limit, in the order of sandboxes and in bytes.
//
// When a starting sandbox does not fit, lacking is how much memory is missing, above zero, and no
// share is returned. A start fits when its minimum is free after every running sandbox has kept
// its minimum and what it occupies, up to its recommended memory. The [balanceMargin] above that
// is not a must: a start may leave a running sandbox without it, and that sandbox takes memory
// back from its balloon if it needs it (the developer's decision: a build or a short instance
// needs its minimum for a little while). Running sandboxes alone are never refused: each keeps
// what it occupies, even when together they pass the limit.
func Balance(limit int64, sandboxes []Share) (shares []int64, lacking int64) {
	// 1 and 2: every sandbox takes its minimum and keeps what it occupies.
	shares = make([]int64, len(sandboxes))
	left := limit / megabyte
	for i, s := range sandboxes {
		shares[i] = max(s.Min/megabyte, min(megabytes(s.Occupied), s.Recommended/megabyte))
		left -= shares[i]
	}
	if left < 0 {
		for _, s := range sandboxes {
			if s.New {
				return nil, -left * megabyte
			}
		}
		left = 0
	}
	// 3: when there is room, every sandbox takes the margin above its minimum and above what it
	// occupies, in equal parts when there is not enough for all.
	caps := make([]int64, len(sandboxes))
	for i, s := range sandboxes {
		above := max(s.Min, min(s.Occupied, s.Recommended))
		caps[i] = min(megabytes(above+balanceMargin), s.Recommended/megabyte)
	}
	left = splitEqually(left, shares, caps)
	// 4: the sandboxes split what is left, each up to its recommended memory.
	for i, s := range sandboxes {
		caps[i] = s.Recommended / megabyte
	}
	splitEqually(left, shares, caps)
	for i := range shares {
		shares[i] *= megabyte
	}
	return shares, 0
}

// megabytes returns a number of bytes in MB, rounded up.
func megabytes(bytes int64) int64 {
	return (bytes + megabyte - 1) / megabyte
}

// splitEqually adds what is left to the shares in equal parts, each share up to its cap, and
// returns what no share could take. What one share cannot take goes to the others.
func splitEqually(left int64, shares, caps []int64) int64 {
	for {
		var open []int
		for i := range shares {
			if shares[i] < caps[i] {
				open = append(open, i)
			}
		}
		// Less than 1 MB for each stays with the host.
		if len(open) == 0 || left < int64(len(open)) {
			return left
		}
		part := left / int64(len(open))
		for _, i := range open {
			add := min(part, caps[i]-shares[i])
			shares[i] += add
			left -= add
		}
	}
}
