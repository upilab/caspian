//go:build linux

// Tests for the entry point of caspian-init.
//
// These tests need no VM. They check that, run as any other process than process 1, it reports
// its version.
package main

import (
	"bytes"
	"testing"
)

func TestRunVersion(t *testing.T) {
	var stdout bytes.Buffer
	if code := run([]string{"--version"}, &stdout); code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
	if got := stdout.String(); got != "caspian-init dev\n" {
		t.Fatalf("stdout %q, want %q", got, "caspian-init dev\n")
	}
}
