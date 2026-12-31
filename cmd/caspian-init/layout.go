//go:build linux

// The layout version of the work disk, which holds the user's work and home.
//
// A later Caspian that moves something on the disk can migrate one it finds with an older
// version, and an earlier one refuses a disk with a later version instead of misreading it. A disk
// without the version file has layout 1 and gets the file.
//
// Key responsibilities:
//
//   - Check: reads caspian-layout at the work disk's root, outside every folder the VM sees, and
//     refuses a version that is not a number, and one later than this Caspian's with the advice
//     to update Caspian.
//   - New disks: writes the file with layout 1 on a disk without it.

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// workLayout is the work disk's layout: work/ at /work, home/dev/ over the
// image's home, and etc/caspian/ssh/ with the SSH host key. Raise it, with a
// migration, whenever something on the disk moves.
const workLayout = 1

// layoutFile records the layout version at the work disk's root, outside
// every folder the VM sees.
const layoutFile = "caspian-layout"

// checkWorkLayout reads the layout version of the work disk mounted at dir.
// A disk without the file, new or made before it existed, has layout 1 and
// gets the file; a disk from a later Caspian is refused.
func checkWorkLayout(dir string) error {
	path := filepath.Join(dir, layoutFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return writeFileAtomic(path, []byte(strconv.Itoa(workLayout)+"\n"), 0o644)
	}
	if err != nil {
		return err
	}
	version, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return fmt.Errorf("the work disk's %s is not a version number: %q", layoutFile, data)
	}
	if version > workLayout {
		return fmt.Errorf("the work disk has layout %d, from a later Caspian, which this one (layout %d) would "+
			"misread: update Caspian", version, workLayout)
	}
	return nil
}
