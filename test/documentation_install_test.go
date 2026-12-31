// Test of installing the documentation on the host. It needs no VM.

package test

import (
	"os"
	"path/filepath"
	"testing"

	"caspian"
)

func TestWriteDocumentationReplacesThePages(t *testing.T) {
	folder := t.TempDir()
	old, other := filepath.Join(folder, "doc", "removed_page.md"), filepath.Join(folder, "host.yaml")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{old, other} {
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Twice, as setup and each update do.
	for range 2 {
		if err := caspian.WriteDocumentation(folder); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("a page that this version does not have stays: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("a file that is not documentation is gone: %v", err)
	}
	installed := []string{"README.md", "CONTRIBUTING.md", "go.mod", "LICENSE", "NOTICE", "licenses/caspian.txt",
		"doc/configuration/gitlab.md", caspian.Pictures + "/security.drawio.png"}
	for _, name := range installed {
		if info, err := os.Stat(filepath.Join(folder, name)); err != nil || info.Size() == 0 {
			t.Errorf("%s is not installed: %v", name, err)
		}
	}
}
