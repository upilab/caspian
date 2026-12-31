//go:build linux

// System test of `caspian setup` over another version, which is how a local build is installed.
//
// This test needs KVM and runs on the test machine. A second version, in a release folder as
// scripts/build.py builds it, installs itself while an instance of the first one runs:
// its setup takes the initramfs from the folder, replaces the binary, keeps what the running
// instance started with, and removes an older component.

package test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/selfupdate"
)

func TestSetupOverAnotherVersion(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}
	write := func(path string, data []byte, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, mode); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	installed := filepath.Join(e.home, ".local", "bin", "caspian")
	write(installed, read(e.caspian), 0o755)
	stored := filepath.Join(e.home, ".caspian", "components", "initramfs")
	write(filepath.Join(stored, "0.0.0-old", "initramfs.cpio.gz"), []byte("old"), 0o644)

	// The second version differs in its version and its initramfs's, and shares the other components.
	const first, second = "0.0.0-system-test", "0.0.1-system-test"
	built := filepath.Join(e.home, "components")
	var m selfupdate.Manifest
	if err := json.Unmarshal(read(filepath.Join(built, "manifest.json")), &m); err != nil {
		t.Fatal(err)
	}
	m.Version = second
	for i := range m.Components {
		if m.Components[i].Name == "initramfs" {
			m.Components[i].Version = second
		}
	}
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(e.home, "local-build")
	write(filepath.Join(folder, "manifest.json"), manifest, 0o644)
	write(filepath.Join(folder, "VERSION"), []byte(second+"\n"), 0o644)
	write(filepath.Join(folder, "SHA256SUMS"), nil, 0o644)
	write(filepath.Join(folder, "initramfs.cpio.gz"), read(filepath.Join(built, "initramfs.cpio.gz")), 0o644)
	if err := os.Mkdir(filepath.Join(folder, "components"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Setup cleans up, so it runs with a cache folder of its own: the test's is the one the other
	// tests share, whose orgs this test does not know.
	own := e
	own.cache = t.TempDir()
	own.caspian = filepath.Join(folder, "caspian-linux-amd64")
	mustRun(t, []string{"CGO_ENABLED=0"}, "go", "build", "-o", own.caspian, "-ldflags",
		"-X main.version="+second+" -X caspian/internal/selfupdate.manifestBase64="+
			base64.StdEncoding.EncodeToString(manifest), "./cmd/caspian")

	out, ok := own.run(t, "setup")
	if !ok || !strings.Contains(out, "from the release folder") ||
		!strings.Contains(out, "Removed  initramfs  0.0.0-old") {
		t.Errorf("setup installs from its folder and removes the old initramfs:\n%s", out)
	}
	own.caspian = installed
	if out, ok := own.run(t, "--version"); !ok || !strings.HasPrefix(out, "caspian "+second+"\n") {
		t.Errorf("the installed binary is the second version:\n%s", out)
	}
	for version, want := range map[string]bool{"0.0.0-old": false, first: true, second: true} {
		_, err := os.Stat(filepath.Join(stored, version, "initramfs.cpio.gz"))
		if got := err == nil; got != want {
			t.Errorf("the initramfs %s is stored: %v, want %v", version, got, want)
		}
	}
	// The instance ran through it, and the second version talks to it.
	if out, ok := own.run(t, "-C", repo, "shell", "main", "--", "echo", "still", "here"); !ok ||
		!strings.Contains(out, "still here") {
		t.Errorf("the running instance answers the second version:\n%s", out)
	}
}
