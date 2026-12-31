//go:build linux

// Caspian's programs and files for the VM, in the initramfs's /opt/caspian.
//
// They come with the release, as the guest does, so every VM and every image build has the host's
// version and no image keeps a copy.
//
// Key responsibilities:
//
//   - Mount: /opt/caspian, read-only, in the root the guest switches into, in a VM and in the
//     builder.
//   - PATH: in a VM, a link in /usr/local/bin for each program in /opt/caspian/bin. Builds get
//     the folder and the programs through buildah's mounts, which leave nothing in the image.

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Where Caspian's programs for the VM are, in the initramfs and in the root
// the guest switches into, and where their links go.
const (
	optDir   = "/opt/caspian"
	optBin   = optDir + "/bin"
	localBin = "/usr/local/bin"
)

// mountOpt mounts the initramfs's /opt/caspian folder read-only at the same
// path under root. An initramfs without the folder mounts nothing.
func mountOpt(root string) error {
	if _, err := os.Stat(optDir); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	target := filepath.Join(root, optDir)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	if err := unix.Mount(optDir, target, "", unix.MS_BIND, ""); err != nil {
		return fmt.Errorf("mount %s: %w", optDir, err)
	}
	// A bind mount becomes read-only only when it is mounted again.
	if err := unix.Mount("", target, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY, ""); err != nil {
		return fmt.Errorf("make %s read-only: %w", optDir, err)
	}
	return nil
}

// optPrograms returns the names of the programs in bin, in name order;
// none when there is no such folder.
func optPrograms(bin string) ([]string, error) {
	entries, err := os.ReadDir(bin)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// linkOpt links each program in bin from dir, so it is on every PATH. A
// link from an earlier boot is made again; a file of the image's own with the
// same name stays, with a line in the log.
func linkOpt(bin, dir string) error {
	names, err := optPrograms(bin)
	if err != nil {
		return err
	}
	for _, name := range names {
		link := filepath.Join(dir, name)
		info, err := os.Lstat(link)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return err
		case info.Mode()&fs.ModeSymlink != 0:
			if err := os.Remove(link); err != nil {
				return err
			}
		default:
			logf("%s is the image's own, so Caspian's %s is not linked there", link, name)
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.Symlink(filepath.Join(bin, name), link); err != nil {
			return err
		}
	}
	return nil
}

// optVolumes returns buildah's options that mount dir (/opt/caspian)
// read-only into a build's steps at the same path, and each of its
// programs at /usr/local/bin, so a step finds them on PATH; none when there is
// no such folder.
func optVolumes(dir string) ([]string, error) {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	bin := filepath.Join(dir, "bin")
	names, err := optPrograms(bin)
	if err != nil {
		return nil, err
	}
	args := []string{"--volume", dir + ":" + optDir + ":ro"}
	for _, name := range names {
		args = append(args, "--volume", filepath.Join(bin, name)+":"+filepath.Join(localBin, name)+":ro")
	}
	return args, nil
}
