// No symbolic links below a shared folder.
//
// A shared folder that sits inside another one, of this instance or another, can be redirected
// by the VM that shares the outer one: it can replace a folder on the inner one's path with a
// symbolic link, say to ~/.ssh, and virtiofsd would follow it on the next start. So below any
// folder an instance shares, a mount's path must hold no symbolic link.
//
// Key responsibilities:
//
//   - Shared folders: the host folders that this configuration shares, and those that the
//     instances on this machine shared when they last started.
//   - Check: before each start, Caspian refuses a mount whose path goes through a symbolic link
//     below one of those folders, and asks for the real path in the mount.

package instance

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"caspian/internal/config"
	"caspian/internal/state"
)

// sharedFolders returns the host folders that instances on this machine
// share, as they last started, and the ones this configuration shares.
func sharedFolders(paths state.Paths, own []config.Mount) []string {
	var folders []string
	for _, m := range own {
		folders = append(folders, filepath.Clean(m.Host))
	}
	files, _ := filepath.Glob(filepath.Join(paths.State, "*", "*", "*", configFile))
	for _, file := range files {
		var started config.Config
		if readJSON(file, &started) != nil {
			continue
		}
		for _, m := range started.Mounts {
			folders = append(folders, filepath.Clean(m.Host))
		}
	}
	return folders
}

// checkSharedLinks refuses a mount whose path, below a folder that an
// instance shares, goes through a symbolic link.
func checkSharedLinks(paths state.Paths, mounts []config.Mount) error {
	shared := sharedFolders(paths, mounts)
	for _, m := range mounts {
		host := filepath.Clean(m.Host)
		for _, outer := range shared {
			rel, err := filepath.Rel(outer, host)
			if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
				continue // not inside this shared folder
			}
			path := outer
			for _, part := range strings.Split(rel, string(filepath.Separator)) {
				path = filepath.Join(path, part)
				if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
					return fmt.Errorf("the shared folder %s goes through the symbolic link %s, inside %s, which a VM "+
						"shares and could have replaced; write the real path in the mount", m.Written, path, outer)
				}
			}
		}
	}
	return nil
}
