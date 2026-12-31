//go:build linux

// Tests for the part of `caspian cleanup` that needs Linux: the work folders of stopped builds.
//
// These tests need no VM. They check that cleanup removes a stopped build's folder, which only
// the build-cache lock of Linux tells apart from a running build's.

package instance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/image"
)

func TestCleanupRemovesUnfinishedBuilds(t *testing.T) {
	home, paths, manifest := cleanupMachine(t)
	work := filepath.Join(paths.Images("organization1"), "project1", image.WorkPrefix+"3")
	for _, path := range []string{filepath.Join(work, image.DiskFile), paths.BuildCache("organization1")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	items, err := Cleanup(home, paths, manifest, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := summary(items); !strings.Contains(got, "removed unfinished build organization1/project1:3: "+
		"a stopped build left it") {
		t.Errorf("cleanup removes the stopped build's folder:\n%s", got)
	}
	if _, err := os.Stat(work); !os.IsNotExist(err) {
		t.Errorf("%s is left", work)
	}
}
