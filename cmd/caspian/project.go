// The `caspian project` commands: rm.
//
// `caspian project rm` removes a project from Caspian with its instances, and leaves everything
// outside Caspian's own folders, its setup repository first.
//
// Key responsibilities:
//
//   - Name: the project a name (project or org.project) means, refused when it means several.
//   - Confirmation: shows what goes and what stays, and asks for the typed project name. What
//     goes, the checks before and the removal are in internal/instance (remove.go).

package main

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"caspian/internal/cli"
	"caspian/internal/config"
	"caspian/internal/instance"
	"caspian/internal/state"
	"caspian/internal/ui"
)

// newProjectCommands builds `caspian project` and its subcommands.
func newProjectCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	projectCmd := &cobra.Command{Use: "project", Short: "Remove projects (caspian init creates one)"}

	var force bool
	rmCmd := &cobra.Command{
		Use:   "rm <name>",
		Short: "Remove a project from Caspian with its instances and their disks; its setup repository stays",
		Args:  cli.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return removeProject(cmd, g, args[0], force)
		},
	}
	rmCmd.Flags().BoolVar(&force, "force", false, "stop its running instances and do not ask for the project name")
	projectCmd.AddCommand(rmCmd)

	commands = append(commands, projectCmd)

	return commands
}

// removeProject removes a project from Caspian with its instances, after the
// typed project name unless force (see instance.PlanProjectRemoval for what
// goes and what stays).
func removeProject(cmd *cobra.Command, g *globals, name string, force bool) error {
	home, err := g.home()
	if err != nil {
		return err
	}
	paths, org, project, err := findProject(g, home, name)
	if err != nil {
		return err
	}
	removal, err := instance.PlanProjectRemoval(paths, org, project, force)
	if err != nil {
		return err
	}
	if err := confirmProject(cmd, home, paths, removal, force); err != nil {
		return err
	}
	if err := removal.Remove(cmd.Context(), home, cmd.OutOrStdout()); err != nil {
		return err
	}
	ui.New(cmd.OutOrStdout()).Step("Removed", "project "+org+"."+project, "")
	return nil
}

// confirmProject shows what removing a project deletes and what it keeps,
// then asks for the typed project name unless force.
func confirmProject(cmd *cobra.Command, home state.Home, paths state.Paths, removal instance.ProjectRemoval,
	force bool) error {
	full := removal.Org + "." + removal.Project
	out := cmd.ErrOrStderr()
	_, _ = fmt.Fprintf(out, "Project %s has:\n", full)
	for _, r := range removal.Instances {
		status := "stopped"
		if slices.Contains(removal.Running, r.ID().String()) {
			status = "running, stops first"
		}
		_, _ = fmt.Fprintf(out, "    instance %s (%s)\n", r.Name, status)
	}
	for _, folder := range removal.Folders {
		_, _ = fmt.Fprintln(out, "    "+home.Short(folder))
	}
	kept := "the org's images (`caspian image rm` removes them)"
	if dir, err := instance.ProjectFolder(paths, removal.Org, removal.Project); err == nil {
		kept = "its setup repository " + home.Short(dir) + " and " + kept
	}
	_, _ = fmt.Fprintf(out, "It keeps %s.\n", kept)
	what := "remove the project with its instances, their disks and its caches (" + full + ")"
	return confirmName(cmd, force, "project", removal.Project, what)
}

// findProject works out the project a name (project or org.project) means:
// the one of the setup repository in the current folder, when it is that
// project; otherwise one that Caspian knows on the machine's paths. A name that means several projects is refused.
func findProject(g *globals, home state.Home, name string) (state.Paths, string, string, error) {
	if g.org != "" && !strings.Contains(name, ".") {
		name = g.org + "." + name
	}
	if merged, _, err := folderProject(g, home, io.Discard, false); err == nil && merged != nil {
		c := merged.Config
		if name == c.Project.Name || name == c.Org+"."+c.Project.Name {
			return c.Paths, c.Org, c.Project.Name, nil
		}
	}
	paths, err := config.HostPaths(home)
	if err != nil {
		return state.Paths{}, "", "", err
	}
	found, err := instance.Projects(paths, name)
	if err != nil {
		return state.Paths{}, "", "", err
	}
	switch len(found) {
	case 0:
		return state.Paths{}, "", "", ui.WithHelp(fmt.Errorf("there is no project %s", name), "`caspian status` lists them")
	case 1:
		return paths, found[0][0], found[0][1], nil
	}
	var names []string
	for _, p := range found {
		names = append(names, "  "+p[0]+"."+p[1])
	}
	return state.Paths{}, "", "", fmt.Errorf("%s means several projects; say which one:\n%s", name,
		strings.Join(names, "\n"))
}
