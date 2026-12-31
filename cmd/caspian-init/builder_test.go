//go:build linux

// Tests for unpacking the build context the host sends, and for the builder's control channel.
//
// These tests need no VM. They check that regular files are unpacked, that paths that would
// leave the folder are refused, and that the builder answers the host only what it occupies.
package main

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"caspian/internal/protocol"
)

// tarOf returns a tar stream with one regular file per name.
func tarOf(t *testing.T, files map[string]string) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for name, content := range files {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)),
			Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestReceiveContext(t *testing.T) {
	dir := t.TempDir()
	stream := tarOf(t, map[string]string{"Containerfile": "FROM docker.io/library/ubuntu:26.04\n",
		"src/app.py": "print(1)\n"})
	if err := receiveContext(stream, dir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "src/app.py"))
	if err != nil || string(got) != "print(1)\n" {
		t.Fatalf("src/app.py: %q, %v", got, err)
	}
}

func TestReceiveContextRefusesEscapingPaths(t *testing.T) {
	stream := tarOf(t, map[string]string{"../outside": "x"})
	if err := receiveContext(stream, filepath.Join(t.TempDir(), "context")); err == nil {
		t.Fatal("want an error for a path that leaves the build context")
	}
}

// askBuilder sends one command line to handleBuilderControl over a socket pair and returns
// the whole answer.
func askBuilder(t *testing.T, command string) string {
	t.Helper()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	host, guest := os.NewFile(uintptr(fds[0]), "host"), os.NewFile(uintptr(fds[1]), "guest")
	defer func() { _ = host.Close() }()
	go handleBuilderControl(guest)
	if _, err := host.WriteString(command + "\n"); err != nil {
		t.Fatal(err)
	}
	answer, err := io.ReadAll(host)
	if err != nil {
		t.Fatal(err)
	}
	return string(answer)
}

// The builder answers what it occupies, and no other command of the host.
func TestBuilderControlAnswersOnlyStats(t *testing.T) {
	var stats protocol.GuestStats
	if answer := askBuilder(t, protocol.CommandStats); json.Unmarshal([]byte(answer), &stats) != nil ||
		stats.MemoryTotal <= 0 {
		t.Errorf("STATS answers the builder's memory: %q", answer)
	}
	for _, command := range []string{
		protocol.CommandPowerOff, protocol.CommandShell, protocol.CommandExec + " 0 80 24 true",
		protocol.CommandPS,
	} {
		if answer := askBuilder(t, command); answer != "ERROR unknown command\n" {
			t.Errorf("%s is refused by the builder: %q", command, answer)
		}
	}
}
