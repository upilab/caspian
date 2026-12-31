//go:build linux

// System test of `caspian org rm` on a real org.
//
// These tests need KVM and run on the test machine. They check that it refuses while an instance
// runs, then removes the org's configuration, instances, images and caches.
package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOrgRemove(t *testing.T) {
	e := setup(t)
	// org rm deletes the org's cache: this test works on a private copy of
	// the build cache the other tests share.
	private := filepath.Join(e.home, "cache")
	if shared := filepath.Join(e.cache, "caspian", "organization1", "build-cache.img"); e.cache != private {
		if _, err := os.Stat(shared); err == nil {
			mustRun(t, nil, "mkdir", "-p", filepath.Join(private, "caspian", "organization1"))
			mustRun(t, nil, "cp", "--sparse=always", shared, filepath.Join(private, "caspian", "organization1"))
		}
		e.cache = private
	}
	repo := copyProject(t, e)
	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}
	if out, ok := e.run(t, "-C", repo, "org", "rm", "organization1", "--force"); ok ||
		!strings.Contains(out, "still runs organization1.project1.main") {
		t.Error("org rm refuses while an instance runs")
	}
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Fatal("stop main")
	}
	out, ok := e.run(t, "-C", repo, "org", "rm", "organization1", "--force")
	if !ok || !strings.Contains(out, "Removed  org organization1") {
		t.Fatal("org rm organization1")
	}
	for _, folder := range []string{filepath.Join(e.home, ".caspian", "orgs", "organization1"),
		filepath.Join(e.home, "state", "caspian", "organization1")} {
		if _, err := os.Stat(folder); !os.IsNotExist(err) {
			t.Errorf("%s is left", folder)
		}
	}
}
