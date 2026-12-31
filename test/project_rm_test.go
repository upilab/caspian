//go:build linux

// System test of `caspian project rm` on a real project.
//
// These tests need KVM and run on the test machine. They check that it refuses while an instance
// runs, then with --force stops it and removes the project with its builder's logs, keeping its
// setup repository and the org's image.
package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectRemove(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}
	// create built the image; the builder's logs stay in _builds.
	builder := filepath.Join(e.runDir, "caspian", "organization1", "_builds", "project1")
	if _, err := os.Stat(filepath.Join(builder, "console.log")); err != nil {
		t.Errorf("the builder's logs are in %s: %v", builder, err)
	}
	// From outside the setup repository, the project is found by name.
	if out, ok := e.run(t, "project", "rm", "project1"); ok ||
		!strings.Contains(out, "project organization1.project1 still runs organization1.project1.main") {
		t.Error("project rm refuses while an instance runs")
	}
	out, ok := e.run(t, "project", "rm", "project1", "--force")
	if !ok || !strings.Contains(out, "Stopped  organization1.project1.main") ||
		!strings.Contains(out, "Removed  project organization1.project1") {
		t.Fatal("project rm --force stops the instance and removes the project")
	}
	state := filepath.Join(e.home, "state", "caspian", "organization1")
	for _, gone := range []string{filepath.Join(state, "project1"), builder} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s is left", gone)
		}
	}
	for _, kept := range []string{filepath.Join(repo, "caspian.yaml"),
		filepath.Join(state, "images", "project1", "1", "image.json")} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s is gone", kept)
		}
	}
	if out, _ := e.run(t, "status"); strings.Contains(out, "project1") {
		t.Error("status no longer lists the project")
	}
}
