// Removing an org or a project from Caspian.
//
// A removal has two steps, so the command can show what goes and ask for the typed name in
// between: a plan finds what goes and refuses what must not go, then its Remove deletes it.
// Nothing outside Caspian's own folders changes: setup repositories and the host folders of mounts
// stay.
//
// Key responsibilities:
//
//   - Orgs: what removing an org deletes ([PlanOrgRemoval]), refused while a sandbox of the org
//     runs, and the removal.
//   - Projects: what removing a project deletes ([PlanProjectRemoval]), refused while it builds an
//     image or, unless forced, while its instances run; and the removal, instances first.

package instance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"caspian/internal/config"
	"caspian/internal/scheduler"
	"caspian/internal/state"
	"caspian/internal/ui"
)

// OrgRemoval is what removing an org deletes.
type OrgRemoval struct {
	// Org names the org.
	Org string
	// Folders are the org's folders that exist: its configuration and secrets in
	// ~/.caspian/orgs, and its folders under paths.state (instances, images) and
	// paths.cache.
	Folders []string
	// paths are the paths the org uses.
	paths state.Paths
}

// PlanOrgRemoval finds what removing an org deletes. It refuses when the org has no folders,
// and while a sandbox of the org runs.
func PlanOrgRemoval(home state.Home, paths state.Paths, org string) (OrgRemoval, error) {
	if err := config.CheckOrgName(org); err != nil {
		return OrgRemoval{}, err
	}
	r := OrgRemoval{Org: org, paths: paths}
	for _, folder := range []string{home.Org(org), paths.OrgState(org), paths.OrgCache(org)} {
		if _, err := os.Stat(folder); err == nil {
			r.Folders = append(r.Folders, folder)
		}
	}
	if len(r.Folders) == 0 {
		return OrgRemoval{}, fmt.Errorf("there is no org %s", org)
	}
	running, err := scheduler.Running(paths.OrgRun(org))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return OrgRemoval{}, err
	}
	if len(running) > 0 {
		var names []string
		for _, s := range running {
			names = append(names, s.Name)
		}
		return OrgRemoval{}, fmt.Errorf("org %s still runs %s; stop them first", org, strings.Join(names, ", "))
	}
	return r, nil
}

// Remove deletes the org's folders and its run folder, which holds only what stopped sandboxes
// left. The instances' SSH host keys go with their folders.
func (r OrgRemoval) Remove() error {
	for _, folder := range append(r.Folders, r.paths.OrgRun(r.Org)) {
		if err := os.RemoveAll(folder); err != nil {
			return err
		}
	}
	return nil
}

// ProjectRemoval is what removing a project deletes. The org's images stay: caspian.yaml only
// names them, and other projects may use them.
type ProjectRemoval struct {
	// Org and Project name the project.
	Org, Project string
	// Instances are the project's instances, which go with their disks and SSH host keys.
	Instances []Record
	// Running are the names (org.project.instance) of the instances that run; they stop first.
	Running []string
	// Folders are the project's folders that exist under paths.state and paths.cache.
	Folders []string
	// paths are the paths the project uses.
	paths state.Paths
}

// PlanProjectRemoval finds what removing a project deletes. It refuses while the project builds
// an image, while its instances run unless force (Remove stops them then), and when the project
// has neither instances nor folders.
func PlanProjectRemoval(paths state.Paths, org, project string, force bool) (ProjectRemoval, error) {
	full := org + "." + project
	// A build cannot be stopped from here; it ends on its own.
	builds, err := scheduler.Running(paths.BuildRun(org, project))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ProjectRemoval{}, err
	}
	if len(builds) > 0 {
		return ProjectRemoval{}, fmt.Errorf("project %s is building an image; remove it once the build ends", full)
	}
	r := ProjectRemoval{Org: org, Project: project, paths: paths}
	if r.Instances, err = List(paths, org, project); err != nil {
		return ProjectRemoval{}, err
	}
	for _, record := range r.Instances {
		if _, ok := Running(DirsOf(paths, record.ID())); ok {
			r.Running = append(r.Running, record.ID().String())
		}
	}
	if len(r.Running) > 0 && !force {
		return ProjectRemoval{}, ui.WithHelp(fmt.Errorf("project %s still runs %s", full,
			strings.Join(r.Running, ", ")), "stop them first with `caspian stop <name>`, or add --force to stop them")
	}
	for _, folder := range []string{paths.ProjectState(org, project), paths.ProjectCache(org, project)} {
		if _, err := os.Stat(folder); err == nil {
			r.Folders = append(r.Folders, folder)
		}
	}
	if len(r.Instances) == 0 && len(r.Folders) == 0 {
		return ProjectRemoval{}, ui.WithHelp(fmt.Errorf("there is no project %s", full), "`caspian status` lists them")
	}
	return r, nil
}

// Remove deletes the project: its instances, then its folders, the builder's run folder and its
// own run folder. It prints a line for each instance it removes on out.
func (r ProjectRemoval) Remove(ctx context.Context, home state.Home, out io.Writer) error {
	// Instances go one by one, as `caspian rm` removes them: each stops,
	// loses its SSHFS mounts, then its folders.
	m := Manager{Home: home, Config: config.Config{Org: r.Org, Project: config.Project{Name: r.Project},
		Paths: r.paths}, Out: out}
	for _, record := range r.Instances {
		if err := m.Delete(ctx, record.ID()); err != nil {
			return err
		}
	}
	for _, folder := range r.Folders {
		if err := os.RemoveAll(folder); err != nil {
			return err
		}
	}
	// The builder's folder keeps the logs of the project's last build. The
	// project's run folder held only its instances' folders; it goes when it
	// is empty.
	if err := os.RemoveAll(r.paths.BuildRun(r.Org, r.Project)); err != nil {
		return err
	}
	_ = os.Remove(r.paths.ProjectRun(r.Org, r.Project))
	return nil
}
