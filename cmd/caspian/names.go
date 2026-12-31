// Which instance a command means.
//
// In a project's setup repository, no name means its one instance and a bare name one of its
// instances; elsewhere, or when the project has none of that name, any name that matches one
// instance on the machine. Several matches are listed for the user to choose from.
//
// Key responsibilities:
//
//   - Setup repository: the project of the current folder or -C, recorded and kept to one folder
//     per project.
//   - Instances: the instance a name means, with its own project's manager and its instance's
//     configuration; the name `caspian create` makes.
//   - Projects: the manager of a project given by name, from its recorded setup repository.

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"caspian/internal/config"
	"caspian/internal/instance"
	"caspian/internal/selfupdate"
	"caspian/internal/state"
	"caspian/internal/ui"
)

// folderProject loads the project of the current folder, or -C's, when it is
// a setup repository; merged is nil otherwise. With record, the folder is
// first checked with checkFolder, which may record it as the project's; a
// command that only reads, such as status, passes false.
func folderProject(g *globals, home state.Home, out io.Writer, record bool) (merged *config.Merged, dir string,
	err error) {
	dir, err = g.projectDir()
	if err != nil {
		return nil, "", err
	}
	if dir, err = canonical(dir); err != nil {
		return nil, "", err
	}
	if _, err := os.Stat(filepath.Join(dir, "caspian.yaml")); errors.Is(err, os.ErrNotExist) {
		return nil, dir, nil
	}
	if merged, err = config.Load(config.Options{Dir: dir, Org: g.org, Home: home}); err != nil {
		return nil, "", err
	}
	writeProjectSchema(out, dir, merged)
	if !record {
		return merged, dir, nil
	}
	return merged, dir, checkFolder(g, home, merged, dir, out)
}

// canonical returns a folder's absolute path with its symbolic links
// resolved, so that one folder reached two ways is one setup repository.
func canonical(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real, nil
	}
	return abs, nil
}

// sameFolder reports whether two paths are one folder.
func sameFolder(a, b string) bool {
	ca, errA := canonical(a)
	cb, errB := canonical(b)
	return errA == nil && errB == nil && ca == cb
}

// checkFolder keeps one setup repository per project. A folder whose project
// was renamed (org or name) is refused while the old project has instances,
// since they live under the old name; a second folder for a project whose
// recorded folder still names it is refused; a project whose recorded folder is
// gone or names another project moves to this folder.
func checkFolder(g *globals, home state.Home, merged *config.Merged, dir string, out io.Writer) error {
	paths, err := config.HostPaths(home)
	if err != nil {
		return err
	}
	org, name := merged.Config.Org, merged.Config.Project.Name
	here, err := instance.ProjectsAt(paths, dir)
	if err != nil {
		return err
	}
	for _, p := range here {
		if p == [2]string{org, name} {
			continue
		}
		records, err := instance.List(paths, p[0], p[1])
		if err != nil {
			return err
		}
		if len(records) > 0 {
			var names []string
			for _, r := range records {
				names = append(names, r.Name)
			}
			return fmt.Errorf("this folder is the setup repository of %s.%s, whose instances (%s) live under that "+
				"name; caspian.yaml now names %s.%s: rename it back to keep them, or remove them first (`caspian rm`)",
				p[0], p[1], strings.Join(names, ", "), org, name)
		}
		if err := instance.ForgetProject(paths, p[0], p[1]); err != nil {
			return err
		}
	}
	recorded, err := instance.ProjectFolder(paths, org, name)
	if errors.Is(err, instance.ErrUnknownProject) || err == nil && sameFolder(recorded, dir) {
		return nil // a new project is recorded when it is first built or created
	}
	if err != nil {
		return err
	}
	// The project moves here only when its recorded folder is gone or names
	// another project; one that is there but does not load is not moved.
	if _, err := os.Stat(filepath.Join(recorded, "caspian.yaml")); err == nil {
		other, err := config.Load(config.Options{Dir: recorded, Org: g.org, Home: home})
		if err != nil {
			return fmt.Errorf("%s.%s's setup repository is %s, whose configuration does not load (%w); fix it there, "+
				"or delete it to make this folder the project's", org, name, recorded, err)
		}
		if other.Config.Org == org && other.Config.Project.Name == name {
			return fmt.Errorf("%s.%s already has its setup repository in %s; a project has one folder: work there, "+
				"or give this folder's project another name in caspian.yaml", org, name, recorded)
		}
	}
	ui.New(out).Step("Moved", fmt.Sprintf("%s.%s's setup repository", org, name),
		fmt.Sprintf("now %s (it was %s)", dir, recorded))
	return instance.RecordProject(paths, org, name, dir)
}

// loadProjectAt loads a project from its recorded setup repository, which
// must still name it, and brings its schema for editors up to date; out gets
// the warning when that fails.
func loadProjectAt(g *globals, home state.Home, dir, org, name string, out io.Writer) (*config.Merged, error) {
	if _, err := os.Stat(filepath.Join(dir, "caspian.yaml")); err != nil {
		return nil, fmt.Errorf("the setup repository of %s.%s, %s, is gone (it has no caspian.yaml)", org, name,
			home.Short(dir))
	}
	merged, err := config.Load(config.Options{Dir: dir, Org: g.org, Home: home})
	if err != nil {
		return nil, fmt.Errorf("the setup repository of %s.%s, %s: %w", org, name, dir, err)
	}
	if merged.Config.Org != org || merged.Config.Project.Name != name {
		return nil, fmt.Errorf("the setup repository of %s.%s, %s, now names %s.%s: rename it back to reach %s.%s",
			org, name, dir, merged.Config.Org, merged.Config.Project.Name, org, name)
	}
	writeProjectSchema(out, dir, merged)
	return merged, nil
}

// lookup says how a command may resolve an instance's name.
type lookup struct {
	// strict: in a setup repository, a bare name means only its project's
	// own instance; another project's must be named with its project. The
	// commands that destroy something use it, so they never act on an
	// instance of another project that happens to have the name.
	strict bool
	// tolerant: the command works without the instance's project, when its
	// setup repository is gone or does not load (stop, delete, logs),
	// with the machine's paths.
	tolerant bool
}

// findInstance works out the instance a name means, "" being no name, and
// returns it with its own project's manager.
func findInstance(g *globals, name string, out io.Writer) (instance.Manager, instance.ID, error) {
	return findInstanceWith(g, name, out, lookup{})
}

// findInstanceWith is findInstance with the rules of a command.
func findInstanceWith(g *globals, name string, out io.Writer, how lookup) (instance.Manager, instance.ID, error) {
	home, err := g.home()
	if err != nil {
		return instance.Manager{}, instance.ID{}, err
	}
	paths, err := config.HostPaths(home)
	if err != nil {
		return instance.Manager{}, instance.ID{}, err
	}
	merged, dir, err := folderProject(g, home, out, true)
	if err != nil {
		// A full name does not need this folder's project.
		if !strings.Contains(name, ".") {
			return instance.Manager{}, instance.ID{}, err
		}
		merged = nil
	}
	found, err := instance.Find(paths, name)
	if err != nil {
		return instance.Manager{}, instance.ID{}, err
	}
	// In a setup repository, its project's instances come first.
	if merged != nil && !strings.Contains(name, ".") {
		own := ownInstances(merged.Config, found, name)
		if len(own) > 0 || name == "" || how.strict {
			found = own
		}
	}
	if len(found) != 1 {
		if how.strict && merged != nil && name != "" && len(found) == 0 {
			return instance.Manager{}, instance.ID{}, ui.WithHelp(fmt.Errorf("%s.%s has no instance %s",
				merged.Config.Org, merged.Config.Project.Name, name),
				"to name another project's instance, write it with its project, such as `<project>."+name+"`")
		}
		return instance.Manager{}, instance.ID{}, notOneInstance(merged, name, found)
	}
	id := found[0]
	withProject := true
	if merged == nil || id.Org != merged.Config.Org || id.Project != merged.Config.Project.Name {
		dir, err = instance.ProjectFolder(paths, id.Org, id.Project)
		if err == nil {
			merged, err = loadProjectAt(g, home, dir, id.Org, id.Project, out)
		}
		if err != nil {
			if !how.tolerant {
				return instance.Manager{}, instance.ID{}, err
			}
			// Without its project, the machine's paths still reach it.
			ui.New(out).Warn(err.Error(), "this command works without it")
			merged = &config.Merged{Config: config.Config{Org: id.Org,
				Project: config.Project{Name: id.Project}, Paths: paths}}
			withProject = false
		}
	}
	m, err := newManager(home, dir, merged, out)
	if err != nil || !withProject {
		return m, id, err
	}
	return forInstance(m, id, out, how.tolerant)
}

// forInstance gives the manager the configuration of the instance id, which
// adds its sections of the project's files to the project's. A command that
// works without the project's configuration (tolerant) keeps the project's
// when the instance's declaration is gone or does not load.
func forInstance(m instance.Manager, id instance.ID, out io.Writer, tolerant bool) (instance.Manager,
	instance.ID, error) {
	own, err := m.ForInstance(id.Name)
	if err != nil && tolerant {
		ui.New(out).Warn(err.Error(), "this command works without it")
		return m, id, nil
	}
	if err == nil {
		// The project's warnings were shown with its manager; these are the
		// instance's own.
		var added []string
		for _, w := range own.Merged.Warnings {
			if !slices.Contains(m.Merged.Warnings, w) {
				added = append(added, w)
			}
		}
		warn(out, added)
	}
	return own, id, err
}

// ownInstances returns the instances of a setup repository's project that a
// bare name (or no name) means, among those found on the machine's paths.
func ownInstances(c config.Config, found []instance.ID, name string) []instance.ID {
	var own []instance.ID
	for _, id := range found {
		if id.Org == c.Org && id.Project == c.Project.Name && (name == "" || id.Name == name) {
			own = append(own, id)
		}
	}
	return own
}

// notOneInstance explains why a name did not lead to one instance, listing
// the instances it matches.
func notOneInstance(merged *config.Merged, name string, found []instance.ID) error {
	var what string
	switch {
	case len(found) == 0 && name != "":
		return ui.WithHelp(fmt.Errorf("there is no instance %s", name),
			"`caspian status` lists them, and `caspian create` creates one")
	case len(found) == 0 && merged != nil:
		return ui.WithHelp(fmt.Errorf("%s.%s has no instance yet", merged.Config.Org, merged.Config.Project.Name),
			"`caspian create <name>` creates one")
	case len(found) == 0:
		return ui.WithHelp(errors.New("there is no instance on this machine yet"),
			"`caspian create <name>`, in a project's setup repository, creates one")
	case name != "":
		what = name + " means several instances"
	case merged != nil:
		what = merged.Config.Org + "." + merged.Config.Project.Name + " has several instances"
	default:
		what = "there are several instances on this machine"
	}
	var names []string
	for _, id := range found {
		names = append(names, "  "+id.String())
	}
	return fmt.Errorf("%s; say which one:\n%s", what, strings.Join(names, "\n"))
}

// newManager returns the manager of a project's instances.
func newManager(home state.Home, dir string, merged *config.Merged, out io.Writer) (instance.Manager, error) {
	warn(out, merged.Warnings)
	manifest, err := selfupdate.Current()
	if err != nil {
		return instance.Manager{}, err
	}
	return instance.Manager{
		Home: home, Config: merged.Config, Merged: merged, SetupDir: dir, Manifest: manifest, Caspian: version,
		Out: out,
	}, nil
}

// projectManager returns the manager of a project given by name (project or
// org.project), from its recorded setup repository, or of the current
// folder's project when name is "".
func projectManager(g *globals, name string, out io.Writer) (instance.Manager, error) {
	home, err := g.home()
	if err != nil {
		return instance.Manager{}, err
	}
	merged, dir, err := folderProject(g, home, out, true)
	if err != nil {
		return instance.Manager{}, err
	}
	if name == "" || merged != nil && (name == merged.Config.Project.Name ||
		name == merged.Config.Org+"."+merged.Config.Project.Name) {
		if merged == nil {
			return instance.Manager{}, fmt.Errorf("%s is not a project's setup repository (no caspian.yaml): run "+
				"this there, give it with -C, or name the project", dir)
		}
		return newManager(home, dir, merged, out)
	}
	paths, err := config.HostPaths(home)
	if err != nil {
		return instance.Manager{}, err
	}
	projects, err := instance.Projects(paths, name)
	if err != nil {
		return instance.Manager{}, err
	}
	switch len(projects) {
	case 0:
		return instance.Manager{}, fmt.Errorf("there is no project %s that Caspian knows yet: run the command in "+
			"its setup repository once, or give it with -C", name)
	case 1:
	default:
		var names []string
		for _, p := range projects {
			names = append(names, "  "+p[0]+"."+p[1])
		}
		return instance.Manager{}, fmt.Errorf("%s means several projects; say which one:\n%s", name,
			strings.Join(names, "\n"))
	}
	dir, err = instance.ProjectFolder(paths, projects[0][0], projects[0][1])
	if err != nil {
		return instance.Manager{}, err
	}
	if merged, err = loadProjectAt(g, home, dir, projects[0][0], projects[0][1], out); err != nil {
		return instance.Manager{}, err
	}
	return newManager(home, dir, merged, out)
}

// newInstanceID works out the instance `caspian create` makes and its
// project's manager: a bare name in a setup repository, or
// project.name or org.project.name anywhere Caspian knows the project.
func newInstanceID(g *globals, name string, out io.Writer) (instance.Manager, instance.ID, error) {
	parts := strings.Split(name, ".")
	var project string
	switch len(parts) {
	case 1:
	case 2, 3:
		project = strings.Join(parts[:len(parts)-1], ".")
	default:
		return instance.Manager{}, instance.ID{}, fmt.Errorf("instance %q: want name, project.name or "+
			"org.project.name", name)
	}
	m, err := projectManager(g, project, out)
	if err != nil {
		return instance.Manager{}, instance.ID{}, err
	}
	id, err := m.ID(parts[len(parts)-1])
	if err != nil {
		return m, id, err
	}
	return forInstance(m, id, out, false)
}
