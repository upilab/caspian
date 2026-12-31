//go:build linux

// Package test holds the tests that need KVM.
//
// They run on the test machine through scripts/test-on-machine.sh and skip everywhere else. This
// file checks that KVM is usable without root and answers with the stable API version.
package test

import (
	"testing"

	"caspian/test/kvmtest"
)

// TestKVMAvailable checks that KVM is usable without root and answers with the
// stable API version.
func TestKVMAvailable(t *testing.T) {
	kvmtest.Require(t)
	version, err := kvmtest.APIVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != 12 {
		t.Fatalf("KVM API version %d, want 12", version)
	}
}
