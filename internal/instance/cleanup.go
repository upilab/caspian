// `caspian cleanup`: what Caspian no longer needs on this machine.
//
// Cleanup removes old component versions, unused images and the folders of orgs that no longer
// exist, and says what it keeps back and why. `caspian self-update` runs it after an update. It
// never removes instances, anything in ~/.caspian/orgs, setup repositories or the host folders of
// mounts.
//
// Key responsibilities:
//
//   - Components: the versions the current release does not name and no running VM started with.
//   - Images: those no instance uses and no project's caspian.yaml names, read on its own; an org
//     keeps them all while one of its projects cannot be read, since its image is then unknown.
//   - Orgs: the folders under the paths of an org with no folder in ~/.caspian/orgs and no
//     projects.
//   - Unfinished builds: the work folders that stopped builds left, while no build of their
//     org runs.
//   - Reports: projects whose setup repository is gone, and what running VMs still use.

package instance

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"caspian/internal/config"
	"caspian/internal/image"
	"caspian/internal/scheduler"
	"caspian/internal/selfupdate"
	"caspian/internal/state"
)

// CleanupItem is one thing cleanup removed, or kept back with the reason.
type CleanupItem struct {
	// Removed is true for something removed (or, in a dry run, to remove).
	Removed bool
	// Subject names it, such as "initramfs" or "image organization1/project1:1".
	Subject string
	// Detail says what went with it, or why it stays.
	Detail string
	// Size is the space it took on the host, for a removed item.
	Size int64
}

// cleaner holds what one cleanup needs to know about the machine.
type cleaner struct {
	home    state.Home
	paths   state.Paths
	dryRun  bool
	running []scheduler.Sandbox
	items   []CleanupItem
}

// Cleanup removes what Caspian no longer needs, as the file comment says,
// and returns what it removed and what it kept back. manifest is the
// current release's; a development build's names no components, so they
// all stay. With dryRun nothing is removed.
func Cleanup(home state.Home, paths state.Paths, manifest selfupdate.Manifest, dryRun bool) ([]CleanupItem, error) {
	running, err := scheduler.Running(paths.Run)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	c := &cleaner{home: home, paths: paths, dryRun: dryRun, running: running}
	if err := c.components(manifest); err != nil {
		return nil, err
	}
	removedOrgs, err := c.orgs()
	if err != nil {
		return nil, err
	}
	if err := c.images(removedOrgs); err != nil {
		return nil, err
	}
	if err := c.unfinishedBuilds(removedOrgs); err != nil {
		return nil, err
	}
	return c.items, nil
}

// remove deletes folders, unless this is a dry run, and records them as one
// removed item with the space they took.
func (c *cleaner) remove(subject, detail string, folders ...string) error {
	var size int64
	for _, folder := range folders {
		size += usage(folder)
	}
	if !c.dryRun {
		for _, folder := range folders {
			if err := os.RemoveAll(folder); err != nil {
				return err
			}
		}
	}
	c.items = append(c.items, CleanupItem{Removed: true, Subject: subject, Detail: detail, Size: size})
	return nil
}

// keep records something kept back, with the reason.
func (c *cleaner) keep(subject, detail string) {
	c.items = append(c.items, CleanupItem{Subject: subject, Detail: detail})
}

// components removes the component versions in ~/.caspian/components that
// the manifest does not name and no running VM started with, components no
// release uses any more included.
func (c *cleaner) components(manifest selfupdate.Manifest) error {
	names, err := subfolders(c.home.Components())
	if err != nil || len(names) == 0 {
		return err
	}
	if manifest.Development() {
		c.keep("component versions", "this development build names none, so none is old")
		return nil
	}
	inUse := c.componentsInUse()
	for _, name := range names {
		versions, err := subfolders(filepath.Join(c.home.Components(), name))
		if err != nil {
			return err
		}
		current, _ := manifest.Find(name)
		var old, folders []string
		for _, version := range versions {
			if version == current.Version {
				continue
			}
			if users := inUse[name][version]; len(users) > 0 {
				c.keep(name+" "+version, fmt.Sprintf("%s started with it; a cleanup after %s stopped or "+
					"restarted removes it", strings.Join(users, ", "), itOrThem(users)))
				continue
			}
			old = append(old, version)
			folders = append(folders, c.home.ComponentVersion(name, version))
		}
		if len(old) == 0 {
			continue
		}
		if err := c.remove(name, strings.Join(old, ", "), folders...); err != nil {
			return err
		}
		// A component no release names any more goes with its last version.
		if !c.dryRun {
			_ = os.Remove(filepath.Join(c.home.Components(), name))
		}
	}
	return nil
}

// componentsInUse returns the running VMs by component and version, as their sandbox records name
// them, since a reboot inside a VM reads its kernel and initramfs again.
func (c *cleaner) componentsInUse() map[string]map[string][]string {
	inUse := map[string]map[string][]string{}
	for _, s := range c.running {
		for name, version := range s.Components {
			if inUse[name] == nil {
				inUse[name] = map[string][]string{}
			}
			inUse[name][version] = append(inUse[name][version], s.Name)
		}
	}
	return inUse
}

// orgs removes the folders under the paths of the orgs that no longer exist:
// no folder in ~/.caspian/orgs, no project and no instance. An org needs no
// folder of its own (a caspian.yaml may name an org that was never added),
// so one that still has projects is in use. It returns the orgs it removed.
func (c *cleaner) orgs() (map[string]bool, error) {
	configured, err := config.Orgs(c.home)
	if err != nil {
		return nil, err
	}
	projects, err := Projects(c.paths, "")
	if err != nil {
		return nil, err
	}
	var candidates []string
	for _, dir := range []string{c.paths.State, c.paths.Cache} {
		orgs, err := subfolders(dir)
		if err != nil {
			return nil, err
		}
		for _, org := range orgs {
			if !slices.Contains(configured, org) && !slices.Contains(candidates, org) {
				candidates = append(candidates, org)
			}
		}
	}
	slices.Sort(candidates)
	removed := map[string]bool{}
	for _, org := range candidates {
		if slices.ContainsFunc(projects, func(p [2]string) bool { return p[0] == org }) {
			continue
		}
		if running, _ := scheduler.Running(c.paths.OrgRun(org)); len(running) > 0 {
			c.keep("org "+org, "~/.caspian/orgs/"+org+" is gone, but a VM of it runs: "+running[0].Name)
			continue
		}
		if err := c.remove("org "+org, "~/.caspian/orgs/"+org+" is gone: its images and caches",
			c.paths.OrgState(org), c.paths.OrgCache(org), c.paths.OrgRun(org)); err != nil {
			return nil, err
		}
		removed[org] = true
	}
	return removed, nil
}

// images removes the images that no instance uses and no project's
// caspian.yaml names. An org keeps all its images while one of its projects
// cannot be read (its setup repository is gone, or caspian.yaml does not
// load), since the image that project names is then unknown; such projects
// are reported. Orgs removed as a whole are skipped.
func (c *cleaner) images(removedOrgs map[string]bool) error {
	projects, err := Projects(c.paths, "")
	if err != nil {
		return err
	}
	named := map[image.Ref]bool{}
	unreadable := map[string][]string{}
	for _, p := range projects {
		org, full := p[0], p[0]+"."+p[1]
		dir, err := ProjectFolder(c.paths, org, p[1])
		if err != nil {
			c.keep("project "+full, "Caspian has no record of its setup repository")
			unreadable[org] = append(unreadable[org], full)
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "caspian.yaml")); errors.Is(err, fs.ErrNotExist) {
			c.keep("project "+full, fmt.Sprintf("its setup repository %s is gone: a Caspian command in the "+
				"project's folder records where it is now, and `caspian project rm %s` removes the project",
				c.home.Short(dir), full))
			unreadable[org] = append(unreadable[org], full)
			continue
		}
		// caspian.yaml alone says which image the project names, even when
		// the whole configuration does not load.
		projectOrg, text, err := config.ProjectImage(dir)
		if err == nil {
			var ref image.Ref
			if ref, err = image.ParseRef(text, cmp.Or(projectOrg, org)); err == nil {
				named[ref] = true
				continue
			}
		}
		c.keep("project "+full, fmt.Sprintf("Caspian cannot read which image it names: %v", err))
		unreadable[org] = append(unreadable[org], full)
	}
	for _, org := range sortedKeys(unreadable) {
		c.keep("images of "+org, "they stay while Caspian cannot tell which image "+
			strings.Join(unreadable[org], " and ")+" names")
	}
	store := image.Store{Paths: c.paths}
	infos, err := store.List()
	if err != nil {
		return err
	}
	for _, info := range infos {
		ref := info.Ref()
		if removedOrgs[ref.Org] || unreadable[ref.Org] != nil || named[ref] {
			continue
		}
		users, err := store.UsedBy(ref)
		if err != nil {
			return err
		}
		if len(users) > 0 {
			continue
		}
		if err := c.remove("image "+ref.String(), "no instance uses it and no project names it",
			store.Dir(ref)); err != nil {
			return err
		}
	}
	return nil
}

// unfinishedBuilds removes the work folders that stopped builds left in the
// images of each org, unless a build of the org runs.
func (c *cleaner) unfinishedBuilds(removedOrgs map[string]bool) error {
	orgs, err := subfolders(c.paths.State)
	if err != nil {
		return err
	}
	for _, org := range orgs {
		if removedOrgs[org] {
			continue
		}
		folders, release, err := image.UnfinishedBuilds(c.paths, org)
		if err != nil {
			return err
		}
		for _, folder := range folders {
			name := filepath.Base(filepath.Dir(folder))
			version := strings.TrimPrefix(filepath.Base(folder), image.WorkPrefix)
			if err := c.remove("unfinished build "+org+"/"+name+":"+version, "a stopped build left it",
				folder); err != nil {
				release()
				return err
			}
		}
		release()
	}
	return nil
}

// subfolders returns the names of a folder's subfolders, sorted; none when
// the folder does not exist.
func subfolders(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// usage returns the space the files under path take on the host.
func usage(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
			total += allocated(info)
		}
		return nil
	})
	return total
}

// itOrThem refers to the VMs of a message: "it" for one, "them" for more.
func itOrThem(vms []string) string {
	if len(vms) == 1 {
		return "it"
	}
	return "them"
}

// sortedKeys returns a map's keys, sorted.
func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
