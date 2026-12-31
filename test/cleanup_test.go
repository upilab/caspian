//go:build linux

// System test of `caspian cleanup` on the example project.
//
// These tests need KVM and run on the test machine. They check that a running instance records
// the component versions it started with, that cleanup keeps them and the image the instance
// uses, and that it removes an old component version, a component no release uses and the
// folders of an org that no longer exists, after a dry run that removes nothing.

package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanup(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}
	record, err := os.ReadFile(filepath.Join(e.runDir, "caspian", "organization1", "project1", "main",
		"sandbox.json"))
	if err != nil || !strings.Contains(string(record), `"components":{`) ||
		!strings.Contains(string(record), `"initramfs":`) {
		t.Errorf("the running instance records its components: %s %v", record, err)
	}

	// Leftovers: an older initramfs, a component no release uses, and an org
	// whose folder in ~/.caspian/orgs is gone.
	components := filepath.Join(e.home, ".caspian", "components")
	acme := filepath.Join(e.home, "state", "caspian", "acme")
	leftovers := map[string]string{
		filepath.Join(components, "initramfs", "0.0.1-old", "initramfs.cpio.gz"): "old",
		filepath.Join(components, "base", "21ba9a262d07", "base.tar"):            "old",
		filepath.Join(acme, "images", "shop", "1", "image.json"): `{"org": "acme", "name": "shop", ` +
			`"version": "1"}`,
	}
	for path, content := range leftovers {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Cleanup runs with a cache folder of its own: the test's is the one the
	// other tests share, whose orgs this test does not know.
	own := e
	own.cache = t.TempDir()
	out, ok := own.run(t, "cleanup", "--dry-run")
	if !ok || !strings.Contains(out, "Would remove  initramfs  0.0.1-old") ||
		!strings.Contains(out, "Would remove  base  21ba9a262d07") ||
		!strings.Contains(out, "Would remove  org acme") {
		t.Error("the dry run lists the leftovers")
	}
	for path := range leftovers {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("the dry run removed %s", path)
		}
	}

	out, ok = own.run(t, "cleanup")
	if !ok || !strings.Contains(out, "Removed  initramfs  0.0.1-old") || !strings.Contains(out, "freed") {
		t.Error("cleanup removes the leftovers")
	}
	if strings.Contains(out, "organization1") {
		t.Error("the project, its org and the image its instance uses stay, unmentioned")
	}
	for _, path := range []string{filepath.Join(components, "initramfs", "0.0.1-old"),
		filepath.Join(components, "base"), acme} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s is left", path)
		}
	}
	// The running instance still restarts with its components.
	if _, ok := e.run(t, "-C", repo, "restart", "main"); !ok {
		t.Error("the instance restarts after the cleanup")
	}
	if out, _ := own.run(t, "cleanup"); !strings.Contains(out, "Nothing to clean up.") ||
		strings.Contains(out, "Kept") {
		t.Error("a second cleanup finds nothing")
	}
}
