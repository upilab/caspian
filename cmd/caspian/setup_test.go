// Tests for `caspian setup`.
//
// These tests need no VM. They check the installed binary, which places --remove may delete and
// what it removes, that setup stops before installing anything on a machine that lacks
// something, and the PATH block.
package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/doctor"
	"caspian/internal/state"
)

func TestInstallBinary(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "release", "caspian-linux-amd64")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "bin", "caspian")
	for range 2 {
		if err := installBinary(exe, target); err != nil {
			t.Fatal(err)
		}
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("installed: %v %v", info, err)
	}
	if err := installBinary(target, target); err != nil {
		t.Errorf("the binary that runs from the target stays: %v", err)
	}
}

func TestOwnFolder(t *testing.T) {
	home := state.Home{User: "/home/u", Dir: "/home/u/.caspian"}
	for place, want := range map[string]bool{
		"/home/u/.caspian": true, "/home/u/.local/bin/caspian": true, "/home/u/.local/state/caspian": true,
		"/data/state": false, "/home/u": false,
	} {
		if got := ownFolder(home, place); got != want {
			t.Errorf("%s: %v", place, got)
		}
	}
}

func TestSetupRemove(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	folders := map[string]string{"XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache", "XDG_RUNTIME_DIR": "run"}
	for name, dir := range folders {
		t.Setenv(name, filepath.Join(home, dir))
	}
	for _, path := range []string{".caspian/orgs/organization1/org.yaml", "state/caspian/organization1/x",
		"cache/caspian/organization1/x",
		".local/bin/caspian", ".ssh/config"} {
		writeFile(t, filepath.Join(home, path), "x")
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"setup", "--remove"}, &stdout, &stderr); code == 0 {
		t.Error("without the typed word, nothing is removed")
	}
	if code := run([]string{"setup", "--remove", "--force"}, &stdout, &stderr); code != 0 {
		t.Fatalf("setup --remove --force: %s", stderr.String())
	}
	for _, path := range []string{".caspian", "state/caspian", "cache/caspian", ".local/bin/caspian"} {
		if _, err := os.Stat(filepath.Join(home, path)); !os.IsNotExist(err) {
			t.Errorf("%s is left", path)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".ssh", "config")); err != nil {
		t.Error("the user's own ~/.ssh/config stays")
	}
	if !strings.Contains(stdout.String(), "Caspian is removed") {
		t.Errorf("stdout %q", stdout.String())
	}
}

func TestSetupStopsBeforeInstallingWhenTheMachineLacksSomething(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	old := prerequisites
	prerequisites = func() []doctor.Finding {
		return []doctor.Finding{{Level: doctor.OK, Check: "KVM", Detail: "/dev/kvm is usable"},
			{Level: doctor.Failure, Check: "virtiofsd", Detail: "not installed; `sudo apt install virtiofsd`"}}
	}
	t.Cleanup(func() { prerequisites = old })
	var stdout, stderr bytes.Buffer
	code := run([]string{"setup"}, &stdout, &stderr)
	want := "Caspian needs these first; nothing was installed:\n" +
		"     missing  virtiofsd  not installed; `sudo apt install virtiofsd`\n"
	if code != 1 || !strings.Contains(stdout.String(), want) || stderr.Len() != 0 {
		t.Errorf("exit %d, stdout:\n%s\nstderr: %q", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(filepath.Join(home, ".caspian")); !os.IsNotExist(err) {
		t.Error("nothing is installed")
	}
}

func TestPathBlock(t *testing.T) {
	startup := filepath.Join(t.TempDir(), ".bashrc")
	original := "alias ll='ls -l'"
	writeFile(t, startup, original)
	for range 2 { // twice: added once
		if err := addBlock(startup, pathBlock); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(startup)
	if strings.Count(string(data), pathBlock) != 1 || !strings.HasPrefix(string(data), original+"\n") {
		t.Errorf("after adding:\n%s", data)
	}
	if removed, err := removeBlock(startup, pathBlock); err != nil || !removed {
		t.Fatalf("remove: %v %v", removed, err)
	}
	if data, _ := os.ReadFile(startup); string(data) != original+"\n" {
		t.Errorf("after removing: %q", data)
	}
}

// Setup proposes the machine's memory minus 4 GB, never less than half of it, nor less than 2 GB.
func TestProposedLimit(t *testing.T) {
	for machine, want := range map[int64]string{
		64 << 30:         "60GB",
		32 << 30:         "28GB",
		31<<30 + 300<<20: "27GB", // what a machine with 32 GB reports
		16 << 30:         "12GB",
		8 << 30:          "4GB",
		6 << 30:          "3GB",
		4 << 30:          "2GB",
		1 << 30:          "2GB",
	} {
		if got := proposedLimit(machine); got != want {
			t.Errorf("proposedLimit(%d GB) = %s, want %s", machine>>30, got, want)
		}
	}
}
