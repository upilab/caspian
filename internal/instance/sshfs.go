// The SSHFS mounts of an instance, for `caspian fs mount` and `umount`.
//
// Each mount is recorded in the instance's run folder, so `umount <name>:<path>` finds it, and
// `stop` and `rm` unmount them before the instance stops instead of leaving dead mounts behind.
// Without a folder, a mount goes to ~/.caspian/mounts/<org>/<project>/<name>/<path>.
//
// Key responsibilities:
//
//   - Mount: [Manager.Mount] mounts a folder of an instance, which it starts when it is stopped,
//     at [DefaultMountDir] when no folder is given, and records it; it refuses a host folder that
//     is already a mount point. A mount is a connection to the instance while it lasts.
//   - Unmount: [Manager.Unmount] unmounts one recorded mount, or lists the mounted folders when
//     the one asked for is not among them; before `stop` and `rm`, every mount is unmounted
//     lazily, even one in use.
//   - Listing: [Mounts] returns the recorded mounts of every instance on this machine, which
//     `fs mount` lists when given no folder.

package instance

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"caspian/internal/ssh"
	"caspian/internal/state"
	"caspian/internal/ui"
)

// mountsFile lists an instance's SSHFS mounts, in its run folder.
const mountsFile = "mounts.json"

// SSHFSMount is one SSHFS mount of an instance's folder.
type SSHFSMount struct {
	// Instance is org/project/name.
	Instance string `json:"instance"`
	// Path is the folder in the instance.
	Path string `json:"path"`
	// Dir is the folder on the host.
	Dir string `json:"dir"`
}

// DefaultMountDir is where `fs mount` mounts a folder without a [dir]:
// ~/.caspian/mounts/<org>/<project>/<name>/<path>, by org with Caspian's own
// files.
func DefaultMountDir(home state.Home, id ID, folder string) string {
	return home.Mount(id.Org, id.Project, id.Name, folder)
}

// readMounts returns an instance's recorded mounts.
func readMounts(d Dirs) ([]SSHFSMount, error) {
	var mounts []SSHFSMount
	err := readJSON(filepath.Join(d.Run, mountsFile), &mounts)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return mounts, err
}

// writeMounts records an instance's mounts.
func writeMounts(d Dirs, mounts []SSHFSMount) error {
	if len(mounts) == 0 {
		err := os.Remove(filepath.Join(d.Run, mountsFile))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return writeJSON(filepath.Join(d.Run, mountsFile), mounts)
}

// Mount mounts a folder of an instance at dir with SSHFS; an empty dir means DefaultMountDir.
// It starts a stopped instance, and the mount is a connection to it: an instance that is not in
// the background runs while the folder is mounted.
func (m Manager) Mount(ctx context.Context, id ID, folder, dir string) (string, error) {
	d := m.dirs(id)
	// This command holds the instance until the mount's own SSH session does.
	held, err := m.Connect(ctx, id, KindMount)
	if err != nil {
		return "", err
	}
	defer func() { _ = held.Close() }()
	if dir == "" {
		dir = DefaultMountDir(m.Home, id, folder)
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return "", err
	}
	mounts, err := readMounts(d)
	if err != nil {
		return "", err
	}
	if ssh.Mounted(dir) {
		return "", fmt.Errorf("%s is already a mount point", dir)
	}
	if err := ssh.Mount(m.Home, id.FullSSHName(), folder, dir, ConnectionEnv+"="+KindMount); err != nil {
		return "", err
	}
	mounts = append(mounts, SSHFSMount{Instance: id.String(), Path: folder, Dir: dir})
	return dir, writeMounts(d, mounts)
}

// Unmount unmounts the mount of an instance's folder.
func (m Manager) Unmount(id ID, folder string) (string, error) {
	d := m.dirs(id)
	mounts, err := readMounts(d)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(mounts, func(mount SSHFSMount) bool { return path.Clean(mount.Path) == path.Clean(folder) })
	if i < 0 {
		var paths []string
		for _, mount := range mounts {
			paths = append(paths, mount.Path)
		}
		if len(paths) == 0 {
			return "", fmt.Errorf("%s has no folder mounted", id)
		}
		return "", fmt.Errorf("%s:%s is not mounted; mounted: %s", id.Name, folder, strings.Join(paths, ", "))
	}
	if err := ssh.Unmount(mounts[i].Dir, false); err != nil {
		return "", err
	}
	dir := mounts[i].Dir
	return dir, writeMounts(d, slices.Delete(mounts, i, i+1))
}

// unmountAll unmounts every mount of an instance, even those in use, before
// it stops or is deleted.
func (m Manager) unmountAll(id ID) error {
	d := m.dirs(id)
	mounts, err := readMounts(d)
	if err != nil {
		return err
	}
	for _, mount := range mounts {
		if err := ssh.Unmount(mount.Dir, true); err != nil {
			return err
		}
		ui.New(m.Out).Step("Unmounted", id.String()+":"+mount.Path, mount.Dir)
	}
	return writeMounts(d, nil)
}

// Mounts returns the SSHFS mounts of every instance on this machine.
func Mounts(paths state.Paths) ([]SSHFSMount, error) {
	files, err := filepath.Glob(filepath.Join(paths.InstanceRun("*", "*", "*"), mountsFile))
	if err != nil {
		return nil, err
	}
	var all []SSHFSMount
	for _, file := range files {
		mounts, err := readMounts(Dirs{Run: filepath.Dir(file)})
		if err != nil {
			return nil, err
		}
		all = append(all, mounts...)
	}
	return all, nil
}
