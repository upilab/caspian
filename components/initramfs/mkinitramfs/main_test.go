// Tests for the initramfs archive writer.
//
// These tests need no VM. They check that the archive starts with a newc header, is a multiple
// of four bytes long, ends with the trailer and holds the console device, that the same
// entries always give the same bytes, that a folder's files go under /opt/caspian, and that the
// documentation's pages do too, without pictures.
package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestWriteArchiveIsAlignedAndEnds(t *testing.T) {
	var buf bytes.Buffer
	entries := []entry{
		{name: "init", mode: typeFile | 0o755, data: []byte("abc")},
		{name: "dev/console", mode: typeChar | 0o600, devMajor: 5, devMinor: 1},
	}
	if err := writeArchive(&buf, entries); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if len(out)%4 != 0 {
		t.Errorf("archive length %d is not a multiple of 4", len(out))
	}
	if !strings.HasPrefix(out, "070701") {
		t.Error("archive does not start with a newc header")
	}
	if !strings.Contains(out, "TRAILER!!!") {
		t.Error("archive has no trailer")
	}
	// The device entry carries major 5 and minor 1 in the rdev fields.
	if !strings.Contains(out, "00000005"+"00000001") {
		t.Error("console device numbers are missing")
	}
}

func TestWriteArchiveIsReproducible(t *testing.T) {
	entries := []entry{{name: "init", mode: typeFile | 0o755, data: []byte("same")}}
	var first, second bytes.Buffer
	if err := writeArchive(&first, entries); err != nil {
		t.Fatal(err)
	}
	if err := writeArchive(&second, entries); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Error("the same entries gave different archives")
	}
}

func TestFolderEntriesKeepOnlyTheExecutableBit(t *testing.T) {
	dir := t.TempDir()
	for name, mode := range map[string]os.FileMode{"bin/tool": 0o700, "share/notes.txt": 0o600} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), mode); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := folderEntries(dir, "opt/caspian")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.name+" "+strconv.FormatUint(uint64(e.mode), 8)+" "+string(e.data))
	}
	want := []string{
		"opt 40755 ", "opt/caspian 40755 ", "opt/caspian/bin 40755 ", "opt/caspian/bin/tool 100755 bin/tool",
		"opt/caspian/share 40755 ", "opt/caspian/share/notes.txt 100644 share/notes.txt",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("entries:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if err := os.Symlink("tool", filepath.Join(dir, "bin", "link")); err != nil {
		t.Fatal(err)
	}
	_, err = folderEntries(dir, "opt/caspian")
	if err == nil || !strings.Contains(err.Error(), "only files and folders") {
		t.Errorf("a symbolic link is refused: %v", err)
	}
}

func TestPageEntriesHaveNoPictures(t *testing.T) {
	entries, err := pageEntries("opt/caspian/share")
	if err != nil {
		t.Fatal(err)
	}
	made := map[string]bool{"opt/caspian": true}
	for _, e := range entries {
		// The kernel makes no missing folder, so each comes before what is in it.
		if !made[filepath.Dir(e.name)] {
			t.Errorf("%s comes before its folder", e.name)
		}
		made[e.name] = true
		if strings.HasSuffix(e.name, ".png") {
			t.Errorf("%s is a picture", e.name)
		}
	}
	for _, name := range []string{"README.md", "CONTRIBUTING.md", "go.mod", "LICENSE", "licenses/initramfs.txt",
		"doc/agents.md", "doc/configuration/gitlab.md"} {
		if !made["opt/caspian/share/"+name] {
			t.Errorf("%s is missing", name)
		}
	}
}
