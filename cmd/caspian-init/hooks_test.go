//go:build linux

// Tests for the boot hooks.
//
// These tests need no VM: the hooks are small scripts that record that they ran. They check the
// name order, the files that are skipped, that a service a hook leaves running does not keep the
// boot waiting, that a slow hook is stopped while the next ones still run, and an image without
// hooks.
package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRunBootHooks(t *testing.T) {
	dir, out := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	record := func(word string) string { return "echo " + word + " >> " + out + "\n" }
	hooks := map[string]struct {
		script string
		mode   os.FileMode
	}{
		"10-first": {record("first"), 0o755},
		// A service the hook leaves running does not keep the boot waiting.
		"20-service": {"sleep 2 &\n" + record("service"), 0o755},
		"30-fails":   {"exit 3\n", 0o755},
		// One that runs too long is stopped, and the next ones still run.
		"40-slow":     {"sleep 10\n" + record("slow"), 0o755},
		"50-after":    {record("after"), 0o755},
		".hidden":     {record("hidden"), 0o755},
		"60-backup~":  {record("backup"), 0o755},
		"70-not-exec": {record("not-exec"), 0o644},
	}
	for name, h := range hooks {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+h.script), h.mode); err != nil {
			t.Fatal(err)
		}
	}
	defer func(timeout time.Duration) { bootHookTimeout = timeout }(bootHookTimeout)
	bootHookTimeout = 300 * time.Millisecond
	start := time.Now()
	runBootHooks(dir)
	data, _ := os.ReadFile(out)
	if string(data) != "first\nservice\nafter\n" {
		t.Errorf("the hooks ran in name order, skipping the others: %q", data)
	}
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Errorf("the boot waited %s for a service or a slow hook", took)
	}
	runBootHooks(filepath.Join(dir, "missing")) // an image without hooks
}
