// Tests of the default base's files that need Unix's umask.
//
// These tests need no VM. They check that the default base's files get their modes when it is
// written under umask 077.
package image

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestDefaultBaseModesWhateverTheUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	dir := t.TempDir()
	if err := WriteDefaultBase(dir, ""); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, "Containerfile")); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("the Containerfile under umask 077: %v %v", info, err)
	}
}
