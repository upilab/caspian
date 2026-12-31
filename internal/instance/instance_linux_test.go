// Tests that an instance runs only while its own host process does.
//
// These tests need no VM: the test binary stands in for a host process. They check that a PID
// left in state.json, which may belong to another program by now, does not count, and that an
// instance a build stopped starts again only with its own configuration.
package instance

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"caspian/internal/config"
)

// TestMain lets the test binary stand in for a host process: run with
// CASPIAN_FAKE_HOST=1, it only waits.
func TestMain(m *testing.M) {
	if os.Getenv("CASPIAN_FAKE_HOST") == "1" {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestRunningOnlyWithItsOwnHostProcess(t *testing.T) {
	d := Dirs{State: t.TempDir(), Run: t.TempDir()}
	write := func(pid int) {
		t.Helper()
		if err := writeJSON(filepath.Join(d.Run, stateFile), State{PID: pid}); err != nil {
			t.Fatal(err)
		}
	}
	// A live process that is not this instance's host process: the test's own.
	write(os.Getpid())
	if _, running := Running(d); running {
		t.Error("another program with the PID is no host process")
	}
	write(0)
	if _, running := Running(d); running {
		t.Error("PID 0: stopped")
	}

	host := exec.Command(os.Args[0], HostCommand, d.State, d.Run)
	host.Env = append(os.Environ(), "CASPIAN_FAKE_HOST=1")
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = host.Process.Kill(); _ = host.Wait() }()
	write(host.Process.Pid)
	// Start returns while execve may still be setting up the new program's
	// arguments, which /proc shows only then; the real host process writes
	// its PID long after that.
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if cmdline, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", host.Process.Pid)); len(cmdline) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, running := Running(d); !running {
		t.Error("its own host process runs")
	}
	other := Dirs{State: t.TempDir(), Run: d.Run}
	if isHostProcess(host.Process.Pid, other) {
		t.Error("the host process of another instance is not this one's")
	}
}

// TestAfterRebuildNeedsTheInstancesConfiguration checks that an instance a
// build stopped is started again only with its own configuration, never with
// the project's that a command falls back to when the instance's file does
// not load.
func TestAfterRebuildNeedsTheInstancesConfiguration(t *testing.T) {
	id := ID{Org: "organization1", Project: "project1", Name: "instance1"}
	for what, m := range map[string]Manager{
		"no configuration":          {},
		"the project's":             {Merged: &config.Merged{}},
		"another instance's (main)": {Merged: &config.Merged{Instance: "main"}},
	} {
		err := m.AfterRebuild(context.Background(), id, true)
		if err == nil || !strings.Contains(err.Error(), "not started again") ||
			!strings.Contains(err.Error(), "caspian start organization1.project1.instance1") {
			t.Errorf("%s: %v", what, err)
		}
	}
	if err := (Manager{}).AfterRebuild(context.Background(), id, false); err != nil {
		t.Errorf("an instance that was not running stays stopped: %v", err)
	}
}
