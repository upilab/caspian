// Package state is the only place that knows where Caspian keeps its files on the host.
//
// ~/.caspian holds the configuration, the orgs, the components and Caspian's SSH key, and the
// paths folders of host.yaml hold state, caches and runtime files, with one folder per org
// and, inside it, one per project.
//
// Key responsibilities:
//
//   - Home: [Home] names the files and folders under ~/.caspian, and expands and shortens paths
//     under the user's home with ~.
//   - Paths: [Paths] names the folders of orgs, projects, instances, images, the build cache and
//     running builds under paths, with the XDG folders as defaults ([DefaultPaths]).
package state

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Home is Caspian's folder in the user's home, ~/.caspian.
type Home struct {
	// User is the user's home folder; paths under it are shown with "~".
	User string
	// Dir is ~/.caspian.
	Dir string
}

// DefaultHome returns ~/.caspian for the current user.
func DefaultHome() (Home, error) {
	user, err := os.UserHomeDir()
	if err != nil {
		return Home{}, fmt.Errorf("find the home folder: %w", err)
	}
	return Home{User: user, Dir: filepath.Join(user, ".caspian")}, nil
}

// HostFile is ~/.caspian/host.yaml, this machine's limits and paths.
func (h Home) HostFile() string { return filepath.Join(h.Dir, "host.yaml") }

// Schemas is ~/.caspian/schema, where editors find the schemas of the configuration's files.
func (h Home) Schemas() string { return filepath.Join(h.Dir, "schema") }

// Orgs is the folder that holds one folder per org.
func (h Home) Orgs() string { return filepath.Join(h.Dir, "orgs") }

// Org is an org's folder, which holds its configuration files.
func (h Home) Org(org string) string { return filepath.Join(h.Orgs(), org) }

// OrgSecrets is an org's own secrets folder, which is always loaded.
func (h Home) OrgSecrets(org string) string { return filepath.Join(h.Org(org), "secrets") }

// Components is the folder of the kernel, initramfs, Cloud Hypervisor and
// builder disk, one folder per version.
func (h Home) Components() string { return filepath.Join(h.Dir, "components") }

// Component is where one version of a component's file is stored:
// ~/.caspian/components/<name>/<version>/<file>.
func (h Home) Component(name, version, file string) string {
	return filepath.Join(h.ComponentVersion(name, version), file)
}

// ComponentVersion is the folder of one version of a component:
// ~/.caspian/components/<name>/<version>.
func (h Home) ComponentVersion(name, version string) string {
	return filepath.Join(h.Components(), name, version)
}

// Expand turns a leading "~/" into the user's home folder.
func (h Home) Expand(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return filepath.Join(h.User, rest)
	}
	if path == "~" {
		return h.User
	}
	return path
}

// Short shows a path under the user's home with "~".
func (h Home) Short(path string) string {
	if path == h.User {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, h.User+string(filepath.Separator)); ok && h.User != "" {
		return "~/" + filepath.ToSlash(rest)
	}
	return path
}

// Paths are the folders of paths in host.yaml.
type Paths struct {
	// State holds what must persist: images and instance disks.
	State string
	// Cache holds what can be deleted safely: downloads, package caches.
	Cache string
	// Run holds sockets, process IDs and ports, which end with the session.
	Run string
}

// DefaultPaths returns the XDG folders used when host.yaml sets no paths:
// $XDG_STATE_HOME, $XDG_CACHE_HOME and $XDG_RUNTIME_DIR, each with a caspian
// folder, or their usual defaults under the home folder.
func DefaultPaths(h Home) Paths {
	return Paths{
		State: xdg("XDG_STATE_HOME", filepath.Join(h.User, ".local", "state")),
		Cache: xdg("XDG_CACHE_HOME", filepath.Join(h.User, ".cache")),
		Run:   xdg("XDG_RUNTIME_DIR", filepath.Join(os.TempDir(), fmt.Sprintf("caspian-runtime-%d", os.Getuid()))),
	}
}

// xdg returns $name/caspian, or fallback/caspian when the variable is not set
// to an absolute path.
func xdg(name, fallback string) string { return filepath.Join(xdgDir(name, fallback), "caspian") }

// xdgDir returns $name, or fallback when the variable is not set to an
// absolute path.
func xdgDir(name, fallback string) string {
	if dir := os.Getenv(name); filepath.IsAbs(dir) {
		return dir
	}
	return fallback
}

// OrgState is an org's folder under paths.state: the mount variable $state.
func (p Paths) OrgState(org string) string { return filepath.Join(p.State, org) }

// ProjectState is a project's folder under paths.state: $project_state,
// with one folder per instance.
func (p Paths) ProjectState(org, project string) string {
	return filepath.Join(p.OrgState(org), project)
}

// OrgCache is an org's folder under paths.cache: the mount variable $cache.
func (p Paths) OrgCache(org string) string { return filepath.Join(p.Cache, org) }

// ProjectCache is a project's folder under paths.cache: $project_cache.
func (p Paths) ProjectCache(org, project string) string {
	return filepath.Join(p.OrgCache(org), project)
}

// Images is the folder of an org's project images, one folder per name and
// version.
func (p Paths) Images(org string) string { return filepath.Join(p.OrgState(org), "images") }

// BuildCache is the org's build-cache disk, Buildah's storage in the builder
// VM, shared by the org's builds.
func (p Paths) BuildCache(org string) string {
	return filepath.Join(p.OrgCache(org), "build-cache.img")
}

// OrgRun is an org's folder under paths.run, which holds the run folders of
// its instances and builds.
func (p Paths) OrgRun(org string) string { return filepath.Join(p.Run, org) }

// BuildRun is where a running build of an image keeps its sockets and logs.
// It sits beside the org's projects, which hold their instances' run folders;
// a project name never starts with _, so no project can be called _builds.
func (p Paths) BuildRun(org, name string) string {
	return filepath.Join(p.OrgRun(org), "_builds", name)
}

// Instance is an instance's folder: its disks and its record.
func (p Paths) Instance(org, project, name string) string {
	return filepath.Join(p.ProjectState(org, project), name)
}

// ProjectRun is a project's folder under paths.run, which holds only the
// run folders of its instances.
func (p Paths) ProjectRun(org, project string) string { return filepath.Join(p.OrgRun(org), project) }

// InstanceRun is where a running instance keeps its sockets, process IDs and
// logs.
func (p Paths) InstanceRun(org, project, name string) string {
	return filepath.Join(p.ProjectRun(org, project), name)
}

// Mount is where `caspian fs mount` mounts an instance's folder when no folder
// is given: ~/.caspian/mounts/<org>/<project>/<instance>/<folder>.
func (h Home) Mount(org, project, instance, folder string) string {
	return filepath.Join(h.Dir, "mounts", org, project, instance, folder)
}

// SSH is Caspian's SSH folder: its key pair, known hosts and configuration.
func (h Home) SSH() string { return filepath.Join(h.Dir, "ssh") }

// SSHKey is Caspian's private SSH key; the public half adds ".pub".
func (h Home) SSHKey() string { return filepath.Join(h.SSH(), "id_ed25519") }
