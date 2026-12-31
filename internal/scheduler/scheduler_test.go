// Tests for the records of running sandboxes and the refusal's text.
//
// These tests need no VM. They check the refusal with what runs, largest first, and that only the
// records of live processes count. reserve_test.go tests the balance at a start and a stop.
package scheduler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFullErrorListsWhatRuns(t *testing.T) {
	err := &FullError{Need: "organization1.project1.instance2 needs at least 2GB (its memory_min)", Free: 1536 << 20,
		Limit: 20 << 30, Running: []Holding{
			{Name: "build of organization1/project2:1", Has: 1 << 30, Occupied: -1},
			{Name: "organization1.project1.main", Has: 8 << 30, Occupied: 3 << 30},
			{Name: "organization1.project1.instance1", Has: 8 << 30, Occupied: 7168 << 20}}}
	// What runs, largest first, with what each has and occupies.
	want := "organization1.project1.instance2 needs at least 2GB (its memory_min), but only 1536MB of limits.memory " +
		"(20GB) is free or can be freed. Running now:\n" +
		"  organization1.project1.instance1   has 8GB, occupies 7GB\n" +
		"  organization1.project1.main        has 8GB, occupies 3GB\n" +
		"  build of organization1/project2:1  has 1GB"
	if err.Error() != want {
		t.Errorf("got  %v\nwant %s", err, want)
	}
}

func TestRunningReadsLiveRecords(t *testing.T) {
	run := t.TempDir()
	live := Sandbox{Name: "main", PID: os.Getpid(), Memory: 1}
	if err := Register(filepath.Join(run, "organization1", "project1", "main"), live); err != nil {
		t.Fatal(err)
	}
	gone := Sandbox{Name: "gone", PID: 1 << 30, Memory: 1}
	if err := Register(filepath.Join(run, "organization1", "project1", "gone"), gone); err != nil {
		t.Fatal(err)
	}
	running, err := Running(run)
	if err != nil || len(running) != 1 || running[0].Name != "main" {
		t.Errorf("running: %v %v", running, err)
	}
	if running, err := Running(filepath.Join(run, "missing")); err != nil || len(running) != 0 {
		t.Errorf("a missing run folder has nothing running: %v %v", running, err)
	}
	if err := RequireLimit(0); err == nil || !strings.Contains(err.Error(), "host.yaml") {
		t.Errorf("an unset limit is refused, saying where to set it: %v", err)
	}
	if err := RequireLimit(1 << 30); err != nil {
		t.Errorf("a set limit passes: %v", err)
	}
}
