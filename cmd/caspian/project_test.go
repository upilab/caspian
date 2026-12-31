// Tests for `caspian project rm`.
//
// These tests need no VM; test/project_rm_test.go removes a project whose instance runs. They
// check what goes and what stays, the refusals of a running build and a wrong typed name, and a
// name that means projects in two orgs.
package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectRemove(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	folders := map[string]string{"XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache", "XDG_RUNTIME_DIR": "run"}
	for name, dir := range folders {
		t.Setenv(name, filepath.Join(home, dir))
	}
	// pj1 of personal, with a stopped instance and a cache, next to another
	// project and an image of the org; its setup repository is outside
	// Caspian's folders.
	setup := filepath.Join(home, "Projects", "pj1")
	writeFile(t, filepath.Join(setup, "notes.txt"), "mine")
	state := filepath.Join(home, "state", "caspian", "personal")
	project := filepath.Join(state, "pj1")
	data, _ := json.Marshal(map[string]string{"setup_dir": setup})
	writeFile(t, filepath.Join(project, "project.json"), string(data))
	writeFile(t, filepath.Join(project, "main", "instance.json"),
		`{"org": "personal", "project": "pj1", "name": "main"}`)
	writeFile(t, filepath.Join(project, "main", "work.img"), "disk")
	cache := filepath.Join(home, "cache", "caspian", "personal", "pj1")
	writeFile(t, filepath.Join(cache, "downloads", "x"), "x")
	other := filepath.Join(state, "project2", "project.json")
	writeFile(t, other, `{"setup_dir": "/elsewhere"}`)
	image := filepath.Join(state, "images", "pj1", "1", "image.json")
	writeFile(t, image, `{}`)

	var stdout, stderr bytes.Buffer
	// A build of the project stops it, even with --force. Once the build
	// ends, its logs stay until the project goes.
	builder := filepath.Join(home, "run", "caspian", "personal", "_builds", "pj1")
	record := filepath.Join(builder, "sandbox.json")
	build, _ := json.Marshal(map[string]any{"name": "build of personal/pj1:1", "pid": os.Getpid()})
	writeFile(t, record, string(build))
	writeFile(t, filepath.Join(builder, "console.log"), "built")
	if code := run([]string{"project", "rm", "pj1", "--force"}, &stdout, &stderr); code == 0 ||
		!strings.Contains(stderr.String(), "project personal.pj1 is building an image") {
		t.Errorf("a running build stops it: %s", stderr.String())
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}

	// Without --force, a wrong name stops it.
	stderr.Reset()
	if code := run([]string{"project", "rm", "pj1"}, &stdout, &stderr); code == 0 ||
		!strings.Contains(stderr.String(), "the name did not match") {
		t.Errorf("without the typed name: %s", stderr.String())
	}
	if !strings.Contains(stderr.String(), "instance main (stopped)") ||
		!strings.Contains(stderr.String(), "It keeps its setup repository ~/Projects/pj1") {
		t.Errorf("the prompt says what goes and what stays: %s", stderr.String())
	}
	if _, err := os.Stat(project); err != nil {
		t.Error("nothing is deleted without the typed name")
	}

	stdout.Reset()
	if code := run([]string{"project", "rm", "pj1", "--force"}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "Removed  personal.pj1.main") ||
		!strings.Contains(stdout.String(), "Removed  project personal.pj1") {
		t.Fatalf("project rm --force: %s %s", stdout.String(), stderr.String())
	}
	for _, gone := range []string{project, cache, builder} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s is left", gone)
		}
	}
	// Nothing outside the project's own folders changes.
	for _, kept := range []string{filepath.Join(setup, "notes.txt"), other, image} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s is gone", kept)
		}
	}
	stderr.Reset()
	if code := run([]string{"project", "rm", "pj1", "--force"}, &stdout, &stderr); code == 0 ||
		!strings.Contains(stderr.String(), "there is no project pj1") {
		t.Errorf("a removed project is unknown: %s", stderr.String())
	}
}

func TestProjectRemoveNeedsOneProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	for _, org := range []string{"personal", "work"} {
		writeFile(t, filepath.Join(home, "state", "caspian", org, "web", "project.json"), `{"setup_dir": "/x"}`)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"project", "rm", "web", "--force"}, &stdout, &stderr); code == 0 ||
		!strings.Contains(stderr.String(), "web means several projects") ||
		!strings.Contains(stderr.String(), "personal.web") {
		t.Errorf("a name of two projects is refused: %s", stderr.String())
	}
	stdout.Reset()
	if code := run([]string{"project", "rm", "work.web", "--force"}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "Removed  project work.web") {
		t.Fatalf("org.project names one: %s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(home, "state", "caspian", "personal", "web")); err != nil {
		t.Error("the other org's project is kept")
	}
}
