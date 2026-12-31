// Tests for the image store and the build context.
//
// These tests need no KVM. They check image references, the context's hash and tar stream, that
// reading a context stops at Ctrl-C, and the store's listing, use by instances and removal.
package image

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"caspian/internal/state"
)

func TestParseRef(t *testing.T) {
	for text, want := range map[string]string{"project1:3": "organization1/project1:3",
		"other/project1:3.1": "other/project1:3.1"} {
		ref, err := ParseRef(text, "organization1")
		if err != nil || ref.String() != want {
			t.Errorf("%s: %v %v", text, ref, err)
		}
	}
	for _, bad := range []string{"project1", "Project1:3", "registry.example/team/project1:3", "project1:", "../x:1"} {
		if _, err := ParseRef(bad, "organization1"); err == nil {
			t.Errorf("%s: want an error", bad)
		}
	}
}

// writeContext writes a build context with a Git folder.
func writeContext(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"Containerfile": "FROM docker.io/library/ubuntu:26.04\n", "files/app.py": "print(1)\n", ".git/HEAD": "ref: x\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestContextHashAndTar(t *testing.T) {
	dir := writeContext(t)
	first, err := Hash(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	// Times and Git's folder do not count; content does.
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "Containerfile"), later, later); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if again, _ := Hash(context.Background(), dir); again != first {
		t.Error("touching a file or changing .git must not change the hash")
	}
	if err := os.WriteFile(filepath.Join(dir, "files", "app.py"), []byte("print(2)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, _ := Hash(context.Background(), dir); changed == first {
		t.Error("changed content must change the hash")
	}
	var buf bytes.Buffer
	if err := WriteTar(context.Background(), &buf, dir); err != nil {
		t.Fatal(err)
	}
	var names []string
	archive := tar.NewReader(&buf)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, header.Name)
	}
	if got := strings.Join(names, " "); got != "Containerfile files files/app.py" {
		t.Errorf("tar holds %q", got)
	}
}

// TestContextStopsOnCtrlC checks that reading a build context, which takes
// long for a big folder, stops when the command's context ends.
func TestContextStopsOnCtrlC(t *testing.T) {
	dir := writeContext(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Hash(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Errorf("hash: %v", err)
	}
	if err := WriteTar(ctx, io.Discard, dir); !errors.Is(err, context.Canceled) {
		t.Errorf("tar: %v", err)
	}
}

// storeWithImage returns a store holding organization1/project1:3.
func storeWithImage(t *testing.T) Store {
	t.Helper()
	store := Store{Paths: state.Paths{State: t.TempDir()}}
	ref := Ref{Org: "organization1", Name: "project1", Version: "3"}
	if err := os.MkdirAll(store.Dir(ref), 0o755); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(Info{Org: "organization1", Name: "project1", Version: "3", Hash: "abc", Size: 1 << 20})
	if err := os.WriteFile(filepath.Join(store.Dir(ref), InfoFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return store
}

// useImage writes an instance record that names the image.
func useImage(t *testing.T, store Store, instance, image string) {
	t.Helper()
	dir := store.Paths.Instance("organization1", "project1", instance)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, instanceFile), []byte(`{"image": "`+image+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStore(t *testing.T) {
	store := storeWithImage(t)
	ref := Ref{Org: "organization1", Name: "project1", Version: "3"}
	infos, err := store.List()
	if err != nil || len(infos) != 1 || infos[0].Ref() != ref {
		t.Fatalf("list: %v %v", infos, err)
	}
	useImage(t, store, "main", "organization1/project1:3")
	useImage(t, store, "old", "organization1/project1:2")
	users, err := store.UsedBy(ref)
	if err != nil || strings.Join(users, " ") != "organization1.project1.main" {
		t.Errorf("used by: %v %v", users, err)
	}
	if err := store.Remove(ref); err == nil || !strings.Contains(err.Error(), "organization1.project1.main") {
		t.Errorf("an image in use is kept: %v", err)
	}
	instance := store.Paths.Instance("organization1", "project1", "main")
	if err := os.Remove(filepath.Join(instance, instanceFile)); err != nil {
		t.Fatal(err)
	}
	if err := store.Remove(ref); err != nil {
		t.Errorf("remove: %v", err)
	}
	if err := store.Remove(ref); err == nil {
		t.Error("removing a missing image fails")
	}
}
