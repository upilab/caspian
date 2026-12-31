//go:build linux

// Tests for reading the boot mode, the dev user's IDs and /etc/hosts.
//
// These tests need no VM. They check the builder's and an instance's command lines, users in a
// passwd file, and that /etc/hosts lists localhost and the VM's name before the [hosts] names.
package main

import (
	"os"
	"path/filepath"
	"testing"

	"caspian/internal/protocol"
)

// writeFile writes content to a new file in a test's temporary folder and
// returns its path.
func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestReadMode checks the two command lines the host writes: the builder's,
// with its mode, and an instance's, without one.
func TestReadMode(t *testing.T) {
	for cmdline, want := range map[string]string{
		"console=ttyS0 quiet caspian.mode=builder\n": "builder",
		"console=ttyS0 quiet\n":                      "",
	} {
		got, err := readMode(writeFile(t, "cmdline", cmdline))
		if err != nil || got != want {
			t.Errorf("readMode(%q) = %q, %v; want %q", cmdline, got, err, want)
		}
	}
}

func TestLookupUser(t *testing.T) {
	passwd := writeFile(t, "passwd", "root:x:0:0:root:/root:/bin/bash\ndev:x:1000:1001::/home/dev:/bin/bash\n")
	uid, gid, err := lookupUser(passwd, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if uid != 1000 || gid != 1001 {
		t.Errorf("got %d:%d, want 1000:1001", uid, gid)
	}
	if _, _, err := lookupUser(passwd, "nobody"); err == nil {
		t.Error("want an error for a missing user")
	}
}

// TestHostsFile checks /etc/hosts: localhost and the VM's name come first,
// then the [hosts] names in order.
func TestHostsFile(t *testing.T) {
	hosts := []protocol.Host{{Name: "testbox", Address: "192.168.1.22"}, {Name: "board_a1", Address: "10.20.0.11"}}
	want := "127.0.0.1 localhost\n127.0.1.1 project1\n192.168.1.22 testbox\n10.20.0.11 board_a1\n"
	if got := hostsFile("project1", hosts); got != want {
		t.Errorf("hosts file %q, want %q", got, want)
	}
	if got := hostsFile("project1", nil); got != "127.0.0.1 localhost\n127.0.1.1 project1\n" {
		t.Errorf("without [hosts]: %q", got)
	}
}
