// Writing Caspian's files so that a reader never sees half of one.
//
// [WriteFile] is the one way to write a file that other commands or programs read.
//
// Key responsibilities:
//
//   - Writes: a new private file in the same folder, renamed over the old one, so a reader sees
//     the old file or the new one, never a part.
//   - Links: a link at the path is replaced, not followed.

package state

import (
	"os"
	"path/filepath"
)

// WriteFile writes data to path through a new file in the same folder and a rename, so a reader
// never sees half a file and two writers never share a temporary file. The new file stays private
// (0600) until it is complete, then gets mode. A symbolic link at path is replaced, not followed:
// use it for Caspian's own files, not for a developer's file that may be a link, such as ~/.bashrc.
func WriteFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	// Removes the new file when a step fails; after the rename, nothing is left to remove.
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
