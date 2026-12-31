// Tests for finding instances by name and SSH name.
//
// These tests need no VM. They check every short form of a name, SSH names and their refusal when
// they match several instances, and the host keys `caspian ssh-known-hosts` gives.
package instance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/state"
)

// makeInstance writes an instance's record under paths.
func makeInstance(t *testing.T, paths state.Paths, id ID) {
	t.Helper()
	dir := DirsOf(paths, id).State
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, recordFile), []byte(`{"org": "`+id.Org+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// names returns the full names of ids, joined by spaces.
func names(ids []ID) string {
	var s []string
	for _, id := range ids {
		s = append(s, id.String())
	}
	return strings.Join(s, " ")
}

func TestFind(t *testing.T) {
	paths := state.Paths{State: t.TempDir()}
	for _, id := range []ID{{"organization1", "project1", "main"}, {"organization1", "project1", "instance1"},
		{"organization1", "project2", "main"},
		{"personal", "project3", "instance2"}} {
		makeInstance(t, paths, id)
	}
	// An image folder is no instance.
	if err := os.MkdirAll(filepath.Join(paths.State, "organization1", "images", "project1", "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"": "organization1.project1.instance1 organization1.project1.main organization1.project2.main " +
			"personal.project3.instance2",
		"main":      "organization1.project1.main organization1.project2.main",
		"instance1": "organization1.project1.instance1",
		"project1":  "organization1.project1.instance1 organization1.project1.main",
		// a project: its instances
		"project3": "personal.project3.instance2",
		// a project with one instance
		"project1.main":               "organization1.project1.main",
		"organization1.project2.main": "organization1.project2.main",
		"other.project2.main":         "",
		"nothing":                     "",
	} {
		found, err := Find(paths, name)
		if err != nil || names(found) != want {
			t.Errorf("%q: %q %v, want %q", name, names(found), err, want)
		}
	}
	for _, bad := range []string{"a.b.c.d", "Main", "project1..main", "organization1/project1/main"} {
		if _, err := Find(paths, bad); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

func TestSSHNames(t *testing.T) {
	paths := state.Paths{State: t.TempDir()}
	organization1 := ID{Org: "organization1", Project: "project1", Name: "main"}
	makeInstance(t, paths, organization1)
	if got := SSHName(paths, organization1); got != "project1.main.caspian" {
		t.Errorf("a unique project and name have the short name: %s", got)
	}
	for _, host := range []string{"project1.main.caspian", "organization1.project1.main.caspian", "main.caspian",
		"project1.caspian",
		"Project1.Main.CASPIAN"} {
		if id, err := FindBySSHName(paths, host); err != nil || id != organization1 {
			t.Errorf("%s: %v %v", host, id, err)
		}
	}
	for host, want := range map[string]string{
		"other.caspian":               "there is no instance other",
		"other.project1.main.caspian": "there is no instance other.project1.main",
		"project1.main":               "is not the SSH name of an instance",
		".caspian":                    "is not the SSH name of an instance",
	} {
		if _, err := FindBySSHName(paths, host); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", host, err)
		}
	}

	// A second org with the same project and name: the short names mean both.
	personal := ID{Org: "personal", Project: "project1", Name: "main"}
	makeInstance(t, paths, personal)
	if got := SSHName(paths, organization1); got != "organization1.project1.main.caspian" {
		t.Errorf("a shared project and name needs the full name: %s", got)
	}
	_, err := FindBySSHName(paths, "project1.main.caspian")
	if err == nil ||
		!strings.Contains(err.Error(), "use one of: organization1.project1.main.caspian, personal.project1.main.caspian") {
		t.Errorf("several: %v", err)
	}
	if id, err := FindBySSHName(paths, "personal.project1.main.caspian"); err != nil || id != personal {
		t.Errorf("the full name: %v %v", id, err)
	}
}

func TestHostKey(t *testing.T) {
	paths := state.Paths{State: t.TempDir()}
	id := ID{Org: "organization1", Project: "project1", Name: "main"}
	makeInstance(t, paths, id)
	if _, err := HostKey(paths, id); err == nil {
		t.Error("no key yet")
	}
	file := filepath.Join(DirsOf(paths, id).State, hostKeyFile)
	if err := os.WriteFile(file, []byte("ssh-ed25519 AAAA\n@cert-authority * x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := HostKey(paths, id); err == nil {
		t.Error("a key of two lines is refused")
	}
	if err := os.WriteFile(file, []byte("ssh-ed25519 AAAA root@project1-main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if key, err := HostKey(paths, id); err != nil || key != "ssh-ed25519 AAAA root@project1-main" {
		t.Errorf("%q %v", key, err)
	}
}
