package scheduler

import (
	"slices"
	"testing"
)

const gb = int64(1) << 30

func TestBalance(t *testing.T) {
	cases := []struct {
		name      string
		limit     int64
		sandboxes []Share
		want      []int64
	}{
		{"a large and a small instance", 24 * gb, []Share{
			{Name: "main", Min: 4 * gb, Recommended: 24 * gb, Occupied: 10 * gb},
			{Name: "instance1", Min: 1 * gb, Recommended: 2 * gb, New: true},
		}, []int64{22 * gb, 2 * gb}},
		{"the example after instance1 has stopped", 24 * gb, []Share{
			{Name: "main", Min: 4 * gb, Recommended: 24 * gb, Occupied: 10 * gb},
		}, []int64{24 * gb}},
		{"a sandbox alone gets its recommended memory, not the limit", 24 * gb, []Share{
			{Name: "main", Min: 1 * gb, Recommended: 4 * gb, New: true},
		}, []int64{4 * gb}},
		{"two alike split the limit", 24 * gb, []Share{
			{Name: "a", Min: 4 * gb, Recommended: 16 * gb, Occupied: 2 * gb},
			{Name: "b", Min: 4 * gb, Recommended: 16 * gb, New: true},
		}, []int64{12 * gb, 12 * gb}},
		{"what one cannot take goes to the others", 24 * gb, []Share{
			{Name: "a", Min: 1 * gb, Recommended: 2 * gb, Occupied: gb / 2},
			{Name: "b", Min: 1 * gb, Recommended: 3 * gb, Occupied: gb / 2},
			{Name: "c", Min: 4 * gb, Recommended: 24 * gb, New: true},
		}, []int64{2 * gb, 3 * gb, 19 * gb}},
		{"a sandbox that occupies more than its minimum keeps it, and the rest is split", 24 * gb, []Share{
			{Name: "a", Min: 4 * gb, Recommended: 24 * gb, Occupied: 15 * gb},
			{Name: "b", Min: 4 * gb, Recommended: 24 * gb, New: true},
		}, []int64{16*gb + 3*gb/2, 5*gb + 3*gb/2}},
		{"the margin stops at the recommended memory", 8 * gb, []Share{
			{Name: "a", Min: 1 * gb, Recommended: 4 * gb, Occupied: 4*gb - gb/4},
			{Name: "b", Min: 1 * gb, Recommended: 4 * gb, New: true},
		}, []int64{4 * gb, 4 * gb}},
		{"the margin is split when there is not enough for all", 12 * gb, []Share{
			{Name: "a", Min: 4 * gb, Recommended: 24 * gb, Occupied: 10 * gb},
			{Name: "b", Min: 1 * gb, Recommended: 2 * gb, New: true},
		}, []int64{10*gb + gb/2, 1*gb + gb/2}},
		{"a start fits beside a sandbox that keeps what it occupies without the margin", 24 * gb, []Share{
			{Name: "a", Min: 4 * gb, Recommended: 24 * gb, Occupied: 22*gb + gb/2},
			{Name: "b", Min: 1 * gb, Recommended: 2 * gb, New: true},
		}, []int64{22*gb + 3*gb/4, 1*gb + gb/4}},
		{"a start that takes the last free memory leaves no margin", 24 * gb, []Share{
			{Name: "a", Min: 4 * gb, Recommended: 24 * gb, Occupied: 23 * gb},
			{Name: "b", Min: 1 * gb, Recommended: 2 * gb, New: true},
		}, []int64{23 * gb, 1 * gb}},
		{"running sandboxes that pass the limit keep what they occupy", 8 * gb, []Share{
			{Name: "a", Min: 1 * gb, Recommended: 8 * gb, Occupied: 6 * gb},
			{Name: "b", Min: 1 * gb, Recommended: 8 * gb, Occupied: 5 * gb},
		}, []int64{6 * gb, 5 * gb}},
		{"what a sandbox occupies is rounded up to a whole MB", 4 * gb, []Share{
			{Name: "a", Min: 1 * gb, Recommended: 2 * gb, Occupied: 100<<20 + 1},
		}, []int64{2 * gb}},
	}
	for _, c := range cases {
		got, lacking := Balance(c.limit, c.sandboxes)
		if lacking != 0 || !slices.Equal(got, c.want) {
			t.Errorf("%s: Balance = %v (lacking %d), want %v", c.name, inMB(got), lacking, inMB(c.want))
		}
	}
}

func TestBalanceRefusesAStart(t *testing.T) {
	cases := []struct {
		name      string
		limit     int64
		sandboxes []Share
		lacking   int64
	}{
		{"the minimum does not fit in the limit", 2 * gb, []Share{
			{Name: "a", Min: 4 * gb, Recommended: 8 * gb, New: true},
		}, 2 * gb},
		{"the minimum does not fit beside what runs", 24 * gb, []Share{
			{Name: "a", Min: 4 * gb, Recommended: 24 * gb, Occupied: 22 * gb},
			{Name: "b", Min: 4 * gb, Recommended: 8 * gb, New: true},
		}, 2 * gb},
		{"the start would take what a running sandbox occupies", 24 * gb, []Share{
			{Name: "a", Min: 4 * gb, Recommended: 24 * gb, Occupied: 23*gb + gb/2},
			{Name: "b", Min: 1 * gb, Recommended: 2 * gb, New: true},
		}, gb / 2},
		{"a running sandbox keeps its minimum when it occupies little", 8 * gb, []Share{
			{Name: "a", Min: 6 * gb, Recommended: 8 * gb, Occupied: 1 * gb},
			{Name: "b", Min: 3 * gb, Recommended: 4 * gb, New: true},
		}, 1 * gb},
	}
	for _, c := range cases {
		got, lacking := Balance(c.limit, c.sandboxes)
		if got != nil || lacking != c.lacking {
			t.Errorf("%s: Balance = %v, lacking %d MB, want a refusal that lacks %d MB", c.name, inMB(got),
				lacking>>20, c.lacking>>20)
		}
	}
}

// inMB writes shares in MB, for a message.
func inMB(shares []int64) []int64 {
	out := make([]int64, len(shares))
	for i, s := range shares {
		out[i] = s >> 20
	}
	return out
}
