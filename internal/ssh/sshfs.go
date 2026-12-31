// SSHFS mounts of an instance's folders on the host, for `caspian fs mount` and `umount`.
//
// The mounts go through Caspian's SSH configuration; unmounting a folder that is no longer mounted
// is fine, and a lazy unmount detaches it even while a program uses it, as when the instance stops.
//
// Key responsibilities:
//
//   - Mount: [Mount] mounts a folder of an instance at a host folder, which it creates, and says
//     how to install sshfs when it is missing.
//   - Unmount: [Unmount] uses fusermount3, or fusermount when fusermount3 is missing, and fails
//     only while the folder is still mounted.
//   - Check: [Mounted] reports whether a folder is a mount point, from /proc/self/mounts.

package ssh

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"caspian/internal/state"
	"caspian/internal/ui"
)

// Mount mounts path of the instance with the SSH name host at dir, which it
// creates if needed. sshfs and the SSH session it starts get env on top of
// this process's environment.
func Mount(home state.Home, host, path, dir string, env ...string) error {
	if _, err := exec.LookPath("sshfs"); err != nil {
		return ui.WithHelp(errors.New("fs mount needs sshfs"), "install it with `sudo apt install sshfs`")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	cmd := exec.Command("sshfs", "-F", ConfigFile(home), "-o", "BatchMode=yes", host+":"+path, dir)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("sshfs %s:%s: %v: %s", host, path, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Unmount unmounts an SSHFS folder; a folder that is no longer mounted is
// fine. lazy detaches it even while a program uses it, as when the instance
// stops.
func Unmount(dir string, lazy bool) error {
	tool := "fusermount3"
	if _, err := exec.LookPath(tool); err != nil {
		tool = "fusermount"
	}
	flags := "-u"
	if lazy {
		flags = "-uz"
	}
	out, err := exec.Command(tool, flags, dir).CombinedOutput()
	if err != nil && Mounted(dir) {
		return fmt.Errorf("unmount %s: %v: %s", dir, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Mounted reports whether dir is a mount point, from /proc/self/mounts.
func Mounted(dir string) bool {
	f, err := os.Open("/proc/self/mounts")
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	dir = filepath.Clean(dir)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		// Spaces in mount points are written \040.
		if len(fields) > 1 && strings.ReplaceAll(fields[1], `\040`, " ") == dir {
			return true
		}
	}
	return false
}
