// Tests for the component store and self-update.
//
// These tests need no VM. They run against a local server that plays a release signed with a
// test key, and a local release folder.
//
// Key responsibilities:
//
//   - Store: components are installed and verified, and a wrong checksum is refused.
//   - Update: from a server; a bad signature, an old release or a missing release key is
//     refused, and the built-in key is valid.
//   - Downloads: the addresses on GitHub, the latest version, a missing release, and downloads are
//     bounded.
package selfupdate

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/state"
)

// release is a fake release: its files, by name.
type release struct {
	version string
	files   map[string][]byte
}

// newRelease builds a release with a kernel, a compressed builder disk that
// is mostly zeros, a manifest, a binary and a checksums file signed with key.
func newRelease(t *testing.T, version string, key ed25519.PrivateKey) (*release, Manifest) {
	t.Helper()
	kernel := []byte("kernel " + version)
	disk := make([]byte, 1<<20)
	copy(disk[300000:], "some data in the middle")
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	_, _ = w.Write(disk)
	_ = w.Close()
	// The initramfs is stored compressed, as the kernel loads it: its file
	// ends in .gz but is not a compressed copy to unpack.
	var initramfs bytes.Buffer
	w = gzip.NewWriter(&initramfs)
	_, _ = w.Write([]byte("cpio " + version))
	_ = w.Close()
	m := Manifest{Version: version, Components: []Component{
		{Name: "kernel", Version: "7.2.15-1", File: "vmlinux", SHA256: sha256Hex(kernel)},
		{Name: "builder", Version: version, File: "builder.ext4", Download: "builder.ext4.gz", SHA256: sha256Hex(disk)},
		{Name: "initramfs", Version: version, File: "initramfs.cpio.gz", SHA256: sha256Hex(initramfs.Bytes())},
	}}
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	r := &release{version: version, files: map[string][]byte{
		"vmlinux":           kernel,
		"builder.ext4.gz":   gz.Bytes(),
		"initramfs.cpio.gz": initramfs.Bytes(),
		ManifestFile:        manifest,
		BinaryName():        []byte("#!/bin/sh\necho caspian " + version + "\n"),
	}}
	var sums strings.Builder
	for name, data := range r.files {
		fmt.Fprintf(&sums, "%s  %s\n", sha256Hex(data), name)
	}
	r.files[Checksums] = []byte(sums.String())
	r.files[Signature] = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, r.files[Checksums])))
	return r, m
}

// serve answers like a release source and returns it.
func serve(t *testing.T, r *release) *Source {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/latest" {
			_, _ = fmt.Fprintln(w, r.version)
			return
		}
		name := strings.TrimPrefix(req.URL.Path, "/files/"+r.version+"/")
		if rest, ok := strings.CutPrefix(req.URL.Path, "/components/"); ok {
			name = rest[strings.LastIndex(rest, "/")+1:] // component files are unique by name here
			if name == "initramfs.cpio.gz" {
				http.Error(w, "the initramfs is a file of the release", http.StatusNotFound)
				return
			}
		}
		data, ok := r.files[name]
		if !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(server.Close)
	return &Source{
		Files:      server.URL + "/files/{version}/{file}",
		Components: server.URL + "/components/{name}/{version}/{file}",
		Latest:     server.URL + "/latest",
	}
}

// testKey returns a new signing key and makes this package trust it.
func testKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	old := releaseKeyBase64
	releaseKeyBase64 = base64.StdEncoding.EncodeToString(public)
	t.Cleanup(func() { releaseKeyBase64 = old })
	return private
}

// testHome returns an empty ~/.caspian.
func testHome(t *testing.T) state.Home {
	user := t.TempDir()
	return state.Home{User: user, Dir: filepath.Join(user, ".caspian")}
}

func TestEnsureInstallsAndVerifies(t *testing.T) {
	r, m := newRelease(t, "1.0.0", testKey(t))
	src := serve(t, r)
	home := testHome(t)
	var log bytes.Buffer
	if err := Ensure(context.Background(), home, src, m, &log); err != nil {
		t.Fatal(err)
	}
	statuses, err := Check(home, m)
	if err != nil || statuses[0] != Present || statuses[1] != Present {
		t.Fatalf("statuses %v %v", statuses, err)
	}
	disk, err := os.ReadFile(Path(home, m.Components[1]))
	if err != nil || len(disk) != 1<<20 || !bytes.Contains(disk, []byte("some data in the middle")) {
		t.Errorf("the builder disk is decompressed whole: %d bytes, %v", len(disk), err)
	}
	// Nothing to download the second time; a modified file is replaced.
	log.Reset()
	if err := os.WriteFile(Path(home, m.Components[0]), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Ensure(context.Background(), home, src, m, &log); err != nil {
		t.Fatal(err)
	}
	if got := log.String(); !strings.Contains(got, "kernel") || strings.Contains(got, "builder") {
		t.Errorf("only the modified kernel is downloaded again: %q", got)
	}
}

func TestEnsureRefusesAWrongChecksum(t *testing.T) {
	r, m := newRelease(t, "1.0.0", testKey(t))
	r.files["vmlinux"] = []byte("tampered")
	home := testHome(t)
	err := Ensure(context.Background(), home, serve(t, r), m, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("want a checksum error, got %v", err)
	}
	if _, err := os.Stat(Path(home, m.Components[0])); !os.IsNotExist(err) {
		t.Error("nothing is stored when the checksum is wrong")
	}
}

func TestUpdate(t *testing.T) {
	r, m := newRelease(t, "2.0.0", testKey(t))
	src := serve(t, r)
	home := testHome(t)
	exe := filepath.Join(t.TempDir(), "caspian")
	if err := os.WriteFile(exe, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	result, err := Update(context.Background(), home, src, "1.0.0", exe, io.Discard)
	if err != nil || !result.Replaced || result.To != "2.0.0" {
		t.Fatalf("update: %+v %v", result, err)
	}
	if data, _ := os.ReadFile(exe); !bytes.Contains(data, []byte("caspian 2.0.0")) {
		t.Errorf("the binary was replaced: %q", data)
	}
	if statuses, _ := Check(home, m); statuses[0] != Present || statuses[1] != Present {
		t.Errorf("the new version's components are installed: %v", statuses)
	}
	// Already current: nothing happens.
	if result, err := Update(context.Background(), home, src, "2.0.0", exe, io.Discard); err != nil || result.Replaced {
		t.Errorf("current: %+v %v", result, err)
	}
}

func TestUpdateRefusesABadSignature(t *testing.T) {
	r, _ := newRelease(t, "2.0.0", testKey(t))
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	r.files[Signature] = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(other, r.files[Checksums])))
	exe := filepath.Join(t.TempDir(), "caspian")
	if err := os.WriteFile(exe, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	home := testHome(t)
	_, err := Update(context.Background(), home, serve(t, r), "1.0.0", exe, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("want a signature error, got %v", err)
	}
	if data, _ := os.ReadFile(exe); string(data) != "old binary" {
		t.Error("the binary must stay")
	}
	if _, err := os.Stat(home.Components()); !os.IsNotExist(err) {
		t.Error("no component is installed")
	}
}

func TestUpdateNeedsAReleaseKey(t *testing.T) {
	r, _ := newRelease(t, "2.0.0", testKey(t))
	releaseKeyBase64 = ""
	_, err := Update(context.Background(), testHome(t), serve(t, r), "1.0.0", filepath.Join(t.TempDir(), "x"), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "no release key") {
		t.Fatalf("want a missing key error, got %v", err)
	}
}

func TestManifest(t *testing.T) {
	if m, err := Current(); err != nil || !m.Development() {
		t.Errorf("a test build has no manifest: %+v %v", m, err)
	}
	for _, bad := range []string{
		`{"components":[{"name":"kernel","version":"../..","file":"vmlinux","sha256":"` + strings.Repeat("a", 64) + `"}]}`,
		`{"components":[{"name":"kernel","version":"1","file":"vmlinux","sha256":"short"}]}`,
		`{"components":[{"name":"kernel","version":"1","file":"vmlinux","download":"other","sha256":"` +
			strings.Repeat("a", 64) + `"}]}`,
	} {
		if _, err := ParseManifest([]byte(bad)); err == nil {
			t.Errorf("want an error for %s", bad)
		}
	}
}

func TestTheBuiltInKeyIsValid(t *testing.T) {
	if _, err := releaseKey(); err != nil {
		t.Fatalf("release-key.pub: %v", err)
	}
}

func TestLatestVersion(t *testing.T) {
	for answer, want := range map[string]string{
		"0.2.0\n": "0.2.0", "0.3.0-rc.1": "0.3.0-rc.1", "v0.2.0": "", "": "", "../../x": "", "<html>": "",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, answer)
		}))
		got, err := (&Source{Latest: server.URL}).LatestVersion(context.Background())
		server.Close()
		if got != want || (err == nil) != (want != "") {
			t.Errorf("the answer %q: version %q, error %v, want %q", answer, got, err, want)
		}
	}
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	if _, err := (&Source{Latest: server.URL}).LatestVersion(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "find the latest release") || !strings.Contains(err.Error(), "404") {
		t.Errorf("no release: %v", err)
	}
}

func TestUpdateKeepsANewerVersion(t *testing.T) {
	r, _ := newRelease(t, "0.2.0", testKey(t))
	src := serve(t, r)
	for current, older := range map[string]bool{
		"0.3.0-rc.1": true, "0.3.0": true, "0.2.0": false, "0.2.0-rc.1": false,
		"0.2.0-local.31": false, "0.1.1": false, "dev": false,
	} {
		home, exe := testHome(t), filepath.Join(t.TempDir(), "caspian")
		if err := os.WriteFile(exe, []byte("running binary"), 0o755); err != nil {
			t.Fatal(err)
		}
		result, err := Update(context.Background(), home, src, current, exe, io.Discard)
		if err != nil || result.Older != older || result.Replaced != (!older && current != "0.2.0") {
			t.Errorf("from %s to 0.2.0: %+v %v", current, result, err)
		}
		data, _ := os.ReadFile(exe)
		if stays := string(data) == "running binary"; stays == result.Replaced {
			t.Errorf("from %s to 0.2.0: replaced is %v, and the binary is %q", current, result.Replaced, data)
		}
	}
}

// An old release has a valid signature, so a server could offer its files under a new version.
func TestUpdateRefusesAnOldReleaseUnderANewVersion(t *testing.T) {
	r, _ := newRelease(t, "0.1.0", testKey(t))
	r.version = "9.9.9"
	home, exe := testHome(t), filepath.Join(t.TempDir(), "caspian")
	if err := os.WriteFile(exe, []byte("running binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Update(context.Background(), home, serve(t, r), "0.2.0", exe, io.Discard)
	if err == nil || !strings.Contains(err.Error(), `its files are those of version "0.1.0"`) {
		t.Fatalf("want the version of the files in the error, got %v", err)
	}
	if data, _ := os.ReadFile(exe); string(data) != "running binary" {
		t.Error("the binary must stay")
	}
	if _, err := os.Stat(home.Components()); !os.IsNotExist(err) {
		t.Error("no component is installed")
	}
}

func TestTheDefaultSource(t *testing.T) {
	src := DefaultSource()
	const caspian, components = "https://github.com/upilab/caspian/releases/",
		"https://github.com/upilab/caspian-components/releases/"
	for got, want := range map[string]string{
		src.Latest: caspian + "latest/download/VERSION",
		fill(src.Files, "", "0.2.0", "caspian-linux-amd64"): caspian + "download/v0.2.0/caspian-linux-amd64",
		fill(src.Components, "kernel", "7.2.15-ee3aeb1", "vmlinux.gz"): components +
			"download/kernel-7.2.15-ee3aeb1/vmlinux.gz",
	} {
		if got != want {
			t.Errorf("the address is %s, want %s", got, want)
		}
	}
}

// writeLocalRelease writes a release as a local release folder, as
// `scripts/build.py` lays it out.
func writeLocalRelease(t *testing.T, r *release, m Manifest) string {
	t.Helper()
	dir := t.TempDir()
	write := func(path string, data []byte) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{ManifestFile, BinaryName(), Checksums, "initramfs.cpio.gz"} {
		write(filepath.Join(dir, name), r.files[name])
	}
	for _, c := range m.Components {
		if c.Name == "initramfs" {
			continue
		}
		name := c.Download
		if name == "" {
			name = c.File
		}
		write(filepath.Join(dir, "components", c.Name, c.Version, name), r.files[name])
	}
	write(filepath.Join(dir, VersionFile), []byte(r.version+"\n"))
	return dir
}

// `caspian setup` from a local release folder installs its components without a signature, which
// only a release has, and still checks each one against the manifest of its own binary.
func TestInstallFromALocalRelease(t *testing.T) {
	r, m := newRelease(t, "2.0.0", testKey(t))
	dir := writeLocalRelease(t, r, m)
	if !IsReleaseFolder(dir) || IsReleaseFolder(t.TempDir()) {
		t.Error("a release folder is recognized")
	}
	src, err := LocalSource(dir)
	if err != nil {
		t.Fatal(err)
	}
	home := testHome(t)
	if err := Ensure(context.Background(), home, src, m, io.Discard); err != nil {
		t.Fatalf("install from %s: %v", dir, err)
	}
	statuses, _ := Check(home, m)
	for i, status := range statuses {
		if status != Present {
			t.Errorf("%s is not installed from the folder: %v", m.Components[i].Name, status)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "initramfs.cpio.gz"), []byte("evil"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Ensure(context.Background(), testHome(t), src, m, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "checksum mismatch") {
		t.Errorf("a changed component is refused: %v", err)
	}
}

func TestDownloadsAreBounded(t *testing.T) {
	body := &cappedBody{ReadCloser: io.NopCloser(strings.NewReader(strings.Repeat("x", 100))), left: 10,
		address: "https://example/endless"}
	if _, err := io.ReadAll(body); err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Errorf("a body past the bound: %v", err)
	}
}
