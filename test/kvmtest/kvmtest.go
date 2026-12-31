//go:build linux

// Package kvmtest helps tests that need KVM.
//
// [Require] skips a test, with the reason, where /dev/kvm is missing or not usable by the current
// user, so the same test suite runs everywhere and only does real work on the test machine.
//
// Key responsibilities:
//
//   - Skip: [Require] skips a test unless the current user can open [Device] for reading and
//     writing.
//   - API version: [APIVersion] asks KVM for its API version with the KVM_GET_API_VERSION ioctl;
//     the stable API has version 12.
package kvmtest

import (
	"fmt"
	"os"
	"syscall"
	"testing"
)

// Device is the KVM device node.
const Device = "/dev/kvm"

// ioctlGetAPIVersion is KVM_GET_API_VERSION, _IO(0xAE, 0x00) in linux/kvm.h.
const ioctlGetAPIVersion = 0xAE00

// Require skips the test unless the current user can open /dev/kvm for
// reading and writing.
func Require(t testing.TB) {
	t.Helper()
	f, err := os.OpenFile(Device, os.O_RDWR, 0)
	if err != nil {
		t.Skipf("KVM is not available here (%v); run this test on the test machine", err)
	}
	_ = f.Close()
}

// APIVersion asks KVM for its API version, which is 12 on every kernel that
// supports the stable KVM API.
func APIVersion() (int, error) {
	f, err := os.OpenFile(Device, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	r, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), ioctlGetAPIVersion, 0)
	if errno != 0 {
		return 0, fmt.Errorf("KVM_GET_API_VERSION: %w", errno)
	}
	return int(r), nil
}
