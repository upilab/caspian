// Tests for `caspian cleanup`.
//
// These tests need no VM: a running VM is a sandbox record whose process is the test itself. They
// check which component versions, images and org folders go and which stay, the reports of what
// stays, that a dry run removes nothing, and that a development build keeps every version.

package instance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/scheduler"
	"caspian/internal/selfupdate"
	"caspian/internal/state"
)

// cleanupMachine writes a machine with old components, images and orgs, and
// returns its home, its paths and the current manifest.
func cleanupMachine(t *testing.T) (state.Home, state.Paths, selfupdate.Manifest) {
	user := t.TempDir()
	home := state.Home{User: user, Dir: filepath.Join(user, ".caspian")}
	paths := state.Paths{State: filepath.Join(user, "state"), Cache: filepath.Join(user, "cache"),
		Run: filepath.Join(user, "run")}
	setup := filepath.Join(user, "project1")
	broken := filepath.Join(user, "broken")
	files := map[string]string{
		// organization1.broken uses a module that does not exist, so its
		// configuration does not load; its caspian.yaml still names broken:2.
		filepath.Join(broken, "caspian.yaml"): "project:\n  org: organization1\n  name: broken\n" +
			"  image: \"broken:2\"\n  containerfile: ./Containerfile\nservices:\n  gitlab:\n    from: module.gitlab\n",
		filepath.Join(paths.State, "organization1", "broken", projectFile): `{"setup_dir": "` + broken + `"}`,
		filepath.Join(home.Components(), "builder", "b0", "builder.ext4"):  "b0",
		// organization1.project1 names project1:2; project1:0 has an
		// instance, project1:1 nothing.
		filepath.Join(home.Dir, "orgs", "organization1", "org.yaml"): "",
		filepath.Join(setup, "caspian.yaml"): "project:\n  org: organization1\n  name: project1\n" +
			"  image: \"project1:2\"\n  containerfile: ./Containerfile\n",
		filepath.Join(paths.State, "organization1", "project1", projectFile): `{"setup_dir": "` + setup + `"}`,
		filepath.Join(paths.State, "organization1", "project1", "old", recordFile): `{"org": "organization1", ` +
			`"project": "project1", "name": "old", "image": "organization1/project1:0"}`,
		// organization2.gone's setup repository is gone: its org's images stay.
		filepath.Join(home.Dir, "orgs", "organization2", "org.yaml"):                "",
		filepath.Join(paths.State, "organization2", "gone", projectFile):            `{"setup_dir": "/nowhere"}`,
		filepath.Join(paths.State, "organization2", "images", "gone", "1", "x"):     "",
		filepath.Join(paths.State, "organization3", "web", projectFile):             `{"setup_dir": "/nowhere"}`,
		filepath.Join(paths.State, "acme", "images", "shop", "1", "image.json"):     `{"org": "acme"}`,
		filepath.Join(paths.Cache, "acme", "build-cache.img"):                       "cache",
		filepath.Join(home.Components(), "kernel", "k1", "vmlinux"):                 "k1",
		filepath.Join(home.Components(), "kernel", "k0", "vmlinux"):                 "k0",
		filepath.Join(home.Components(), "initramfs", "v2", "initramfs.cpio.gz"):    "v2",
		filepath.Join(home.Components(), "initramfs", "v1", "initramfs.cpio.gz"):    "v1",
		filepath.Join(home.Components(), "initramfs", "v0", "initramfs.cpio.gz"):    "v0",
		filepath.Join(home.Components(), "base", "21ba9a262d07", "base.tar"):        "old",
		filepath.Join(paths.State, "organization1", "images", "project1", "0", "x"): "",
	}
	for _, image := range []string{"organization1/project1:0", "organization1/project1:1",
		"organization1/project1:2", "organization1/broken:1", "organization1/broken:2", "organization2/gone:1"} {
		org, rest, _ := strings.Cut(image, "/")
		name, version, _ := strings.Cut(rest, ":")
		files[filepath.Join(paths.State, org, "images", name, version, "image.json")] =
			`{"org": "` + org + `", "name": "` + name + `", "version": "` + version + `"}`
	}
	files[filepath.Join(paths.State, "acme", "images", "shop", "1", "image.json")] =
		`{"org": "acme", "name": "shop", "version": "1"}`
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manifest := selfupdate.Manifest{Version: "v2", Components: []selfupdate.Component{
		{Name: "kernel", Version: "k1"}, {Name: "initramfs", Version: "v2"}}}
	return home, paths, manifest
}

// runVM records a running VM, whose process is the test, that started with
// components.
func runVM(t *testing.T, paths state.Paths, name string, components map[string]string) {
	dir := filepath.Join(paths.Run, "organization1", "project1", name)
	if err := scheduler.Register(dir, scheduler.Sandbox{Name: "organization1.project1." + name, PID: os.Getpid(),
		Components: components}); err != nil {
		t.Fatal(err)
	}
}

// summary writes cleanup's items one per line, "removed" or "kept", then the
// subject and the detail.
func summary(items []CleanupItem) string {
	var lines []string
	for _, item := range items {
		verb := "kept"
		if item.Removed {
			verb = "removed"
		}
		lines = append(lines, verb+" "+item.Subject+": "+item.Detail)
	}
	return strings.Join(lines, "\n")
}

func TestCleanup(t *testing.T) {
	home, paths, manifest := cleanupMachine(t)
	runVM(t, paths, "main", map[string]string{"kernel": "k1", "initramfs": "v1"})

	exists := func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	}
	gone := []string{
		home.ComponentVersion("kernel", "k0"), home.ComponentVersion("initramfs", "v0"),
		filepath.Join(home.Components(), "base"),
		paths.OrgState("acme"), paths.OrgCache("acme"),
		filepath.Join(paths.State, "organization1", "images", "project1", "1"),
		filepath.Join(paths.State, "organization1", "images", "broken", "1"),
		home.ComponentVersion("builder", "b0"),
	}
	kept := []string{
		home.ComponentVersion("kernel", "k1"), home.ComponentVersion("initramfs", "v2"),
		home.ComponentVersion("initramfs", "v1"),
		filepath.Join(paths.State, "organization1", "images", "project1", "0"),
		filepath.Join(paths.State, "organization1", "images", "project1", "2"),
		filepath.Join(paths.State, "organization1", "images", "broken", "2"),
		filepath.Join(paths.State, "organization2", "images", "gone", "1"),
		paths.ProjectState("organization2", "gone"), paths.ProjectState("organization3", "web"),
	}

	// A dry run says the same and removes nothing.
	dry, err := Cleanup(home, paths, manifest, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range append(gone, kept...) {
		if !exists(path) {
			t.Errorf("the dry run removed %s", path)
		}
	}

	items, err := Cleanup(home, paths, manifest, false)
	if err != nil {
		t.Fatal(err)
	}
	got := summary(items)
	if summary(dry) != got {
		t.Errorf("the dry run says:\n%s\nthe cleanup:\n%s", summary(dry), got)
	}
	for _, path := range gone {
		if exists(path) {
			t.Errorf("%s is left", path)
		}
	}
	for _, path := range kept {
		if !exists(path) {
			t.Errorf("%s is gone", path)
		}
	}
	// organization3 has no folder in ~/.caspian/orgs, but it has a project:
	// it is in use, as a caspian.yaml may name an org that was never added.
	if strings.Contains(got, "org organization3") {
		t.Errorf("an org with a project is not a leftover:\n%s", got)
	}
	for _, want := range []string{
		"removed kernel: k0", "removed initramfs: v0", "removed base: 21ba9a262d07",
		"removed org acme: ~/.caspian/orgs/acme is gone",
		"removed image organization1/project1:1",
		"removed image organization1/broken:1", "removed builder: b0",
		"kept initramfs v1: organization1.project1.main started with it",
		"kept project organization2.gone: its setup repository /nowhere is gone",
		"kept images of organization2: they stay while Caspian cannot tell which image organization2.gone names",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("cleanup does not say %q:\n%s", want, got)
		}
	}

	// Once nothing is left, a cleanup only repeats what it keeps.
	again, err := Cleanup(home, paths, manifest, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(summary(again), "removed") {
		t.Errorf("a second cleanup removes more:\n%s", summary(again))
	}
}

// TestCleanupByADevelopmentBuild checks that a build without a manifest keeps every component: it
// names none, so it cannot say which ones are old.
func TestCleanupByADevelopmentBuild(t *testing.T) {
	home, paths, _ := cleanupMachine(t)
	items, err := Cleanup(home, paths, selfupdate.Manifest{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := summary(items); !strings.Contains(got, "kept component versions: this development build") {
		t.Errorf("a development build keeps the components:\n%s", got)
	}
}
