//go:build linux

// Test of the user documentation's page about the commands. It needs no VM.

package main

import (
	"io"
	"testing"

	"caspian/internal/cli/clitest"
)

func TestReferenceHasEveryCommand(t *testing.T) {
	clitest.CheckReference(t, newRoot(io.Discard, io.Discard))
}
