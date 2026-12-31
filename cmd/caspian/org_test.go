// Tests for `caspian org rm` and `org base`.
//
// These tests need no VM. They check what removing an org deletes and keeps, and that `org base`
// writes the default base, refuses a missing org and keeps an existing base folder.
package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFile writes a file, creating its folder.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOrgRemove(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	folders := map[string]string{"XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache", "XDG_RUNTIME_DIR": "run"}
	for name, dir := range folders {
		t.Setenv(name, filepath.Join(home, dir))
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"org", "add", "organization1"}, &stdout, &stderr); code != 0 {
		t.Fatalf("org add: %s", stderr.String())
	}
	state := filepath.Join(home, "state", "caspian", "organization1")
	writeFile(t, filepath.Join(state, "project1", "main", "instance.json"), `{"org": "organization1"}`)
	writeFile(t, filepath.Join(state, "images", "project1", "1", "image.json"), `{}`)
	writeFile(t, filepath.Join(home, "cache", "caspian", "organization1", "downloads", "x"), "x")

	// A running sandbox of the org stops it.
	record := filepath.Join(home, "run", "caspian", "organization1", "project1", "main", "sandbox.json")
	data, _ := json.Marshal(map[string]any{"name": "organization1.project1.main", "pid": os.Getpid()})
	writeFile(t, record, string(data))
	stderr.Reset()
	if code := run([]string{"org", "rm", "organization1", "--force"}, &stdout, &stderr); code == 0 ||
		!strings.Contains(stderr.String(), "still runs organization1.project1.main") {
		t.Errorf("a running instance is named: %s", stderr.String())
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}

	// Without --force, a wrong name stops it.
	stderr.Reset()
	if code := run([]string{"org", "rm", "organization1"}, &stdout, &stderr); code == 0 ||
		!strings.Contains(stderr.String(), "the name did not match") {
		t.Errorf("without the typed name: %s", stderr.String())
	}
	if _, err := os.Stat(state); err != nil {
		t.Error("nothing is deleted without the typed name")
	}

	stdout.Reset()
	if code := run([]string{"org", "rm", "organization1", "--force"}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "Removed  org organization1") {
		t.Fatalf("org rm --force: %s", stderr.String())
	}
	for _, folder := range []string{filepath.Join(home, ".caspian", "orgs", "organization1"), state,
		filepath.Join(home, "cache", "caspian", "organization1"), filepath.Join(home, "run", "caspian", "organization1")} {
		if _, err := os.Stat(folder); !os.IsNotExist(err) {
			t.Errorf("%s is left", folder)
		}
	}
	if code := run([]string{"org", "rm", "organization1", "--force"}, &stdout, &stderr); code == 0 {
		t.Error("a missing org is refused")
	}
}

func TestOrgBase(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"org", "base", "organization1"}, &stdout, &stderr); code == 0 ||
		!strings.Contains(stderr.String(), "there is no org organization1") {
		t.Errorf("a missing org: %s", stderr.String())
	}
	if code := run([]string{"org", "add", "organization1"}, &stdout, &stderr); code != 0 {
		t.Fatalf("org add: %s", stderr.String())
	}
	stdout.Reset()
	if code := run([]string{"org", "base", "organization1"}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "caspian/1/ubuntu:26.04 of organization1  in ~/.caspian/orgs/organization1/base") {
		t.Fatalf("org base: %s %s", stdout.String(), stderr.String())
	}
	for _, file := range []string{"Containerfile"} {
		if _, err := os.Stat(filepath.Join(home, ".caspian", "orgs", "organization1", "base", file)); err != nil {
			t.Errorf("%s: %v", file, err)
		}
	}
	stderr.Reset()
	if code := run([]string{"org", "base", "organization1"}, &stdout, &stderr); code == 0 ||
		!strings.Contains(stderr.String(), "exists; delete it first") {
		t.Errorf("an existing base folder is kept: %s", stderr.String())
	}
}
