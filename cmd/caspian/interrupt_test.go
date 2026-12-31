// Tests that Ctrl-C ends every command.
//
// These tests need no VM. They check that the first Ctrl-C cancels the command's context, a second
// quits, and a prompt stops waiting for its answer.
package main

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCtrlCStopsTheCommandThenQuits(t *testing.T) {
	quit := make(chan struct{})
	ctx, interrupted, stop := interrupts(io.Discard, func() { close(quit) })
	defer stop()
	if interrupted() {
		t.Fatal("no signal yet")
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the first Ctrl-C cancels the command's context")
	}
	if !interrupted() {
		t.Error("the command was interrupted")
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	select {
	case <-quit:
	case <-time.After(5 * time.Second):
		t.Fatal("the second Ctrl-C quits")
	}
}

func TestCtrlCEndsAPrompt(t *testing.T) {
	// Nothing is ever written: the answer never comes.
	in, out := io.Pipe()
	defer func() { _ = out.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := readLine(ctx, in); !errors.Is(err, context.Canceled) {
		t.Errorf("readLine: %v", err)
	}
	// An answer, and the end of the input without one, are read as before.
	answer, err := readLine(context.Background(), strings.NewReader("yes\nmore\n"))
	if err != nil || answer != "yes\n" {
		t.Errorf("answer: %q %v", answer, err)
	}
	if answer, err := readLine(context.Background(), strings.NewReader("")); err != nil || answer != "" {
		t.Errorf("no answer: %q %v", answer, err)
	}
}
