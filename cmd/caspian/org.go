// The `caspian org` commands and `caspian init`.
//
// Orgs hold projects, configuration and secrets.
//
// Key responsibilities:
//
//   - Orgs: ls, add, base, which writes Caspian's default base for the org to change, and rm,
//     which deletes the org's folders after the typed org name.
//   - init: writes a new project's setup repository in the current folder.

package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"caspian/internal/cli"
	"caspian/internal/config"
	"caspian/internal/image"
	"caspian/internal/instance"
	"caspian/internal/ui"
)

// newOrgCommands builds `caspian org` and its subcommands.
func newOrgCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	orgCmd := &cobra.Command{Use: "org", Short: "List, create and remove orgs"}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List the orgs",
		Args:  cli.MaxArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := g.home()
			if err != nil {
				return err
			}
			orgs, err := config.Orgs(home)
			if err != nil {
				return err
			}
			for _, org := range orgs {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), org)
			}
			return nil
		},
	}
	orgCmd.AddCommand(lsCmd)

	addCmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Create ~/.caspian/orgs/<name>/ with a skeleton",
		Args:  cli.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := g.home()
			if err != nil {
				return err
			}
			if err := config.AddOrg(home, args[0]); err != nil {
				return err
			}
			ui.New(cmd.OutOrStdout()).Step("Created", "org "+args[0], "in "+home.Short(home.Org(args[0])))
			return nil
		},
	}
	orgCmd.AddCommand(addCmd)

	baseCmd := &cobra.Command{
		Use: "base <name>",
		Short: "Write the default base, " + image.BaseImage + ", to the org's base/ folder, to change it for the " +
			"org's projects",
		Args: cli.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return writeOrgBase(cmd, g, args[0])
		},
	}
	orgCmd.AddCommand(baseCmd)

	var force bool
	rmCmd := &cobra.Command{
		Use:   "rm <name>",
		Short: "Delete an org with everything that belongs to it: configuration, secrets, instances, images, caches",
		Args:  cli.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return removeOrg(cmd, g, args[0], force)
		},
	}
	rmCmd.Flags().BoolVar(&force, "force", false, "do not ask for the org name")
	orgCmd.AddCommand(rmCmd)

	commands = append(commands, orgCmd)

	return commands
}

// writeOrgBase writes Caspian's default base into an org's base/ folder,
// which the org's builds then use instead of the default; it never replaces
// an existing folder.
func writeOrgBase(cmd *cobra.Command, g *globals, org string) error {
	home, err := g.home()
	if err != nil {
		return err
	}
	// The personal org is created on first use, as elsewhere.
	if err := config.EnsureOrg(home, org); err != nil {
		return err
	}
	dir := image.OrgBase(home, org)
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("%s exists; delete it first to start again from Caspian's default", home.Short(dir))
	}
	if err := image.WriteDefaultBase(dir, config.GeneratedLine()); err != nil {
		return err
	}
	p := ui.New(cmd.OutOrStdout())
	p.Step("Written", image.BaseImage+" of "+org, "in "+home.Short(dir))
	p.Note("Change it there: the org's next build that starts FROM " + image.BaseImage + " builds it again.")
	return nil
}

// removeOrg removes an org with everything that belongs to it, after the
// typed org name unless force (see instance.PlanOrgRemoval for what goes).
func removeOrg(cmd *cobra.Command, g *globals, name string, force bool) error {
	home, err := g.home()
	if err != nil {
		return err
	}
	paths, err := config.HostPaths(home)
	if err != nil {
		return err
	}
	removal, err := instance.PlanOrgRemoval(home, paths, name)
	if err != nil {
		return err
	}
	out := cmd.ErrOrStderr()
	_, _ = fmt.Fprintf(out, "Org %s has these folders:\n", name)
	for _, folder := range removal.Folders {
		_, _ = fmt.Fprintln(out, "    "+home.Short(folder))
	}
	what := "delete them: the org's configuration and secrets, its instances with their disks, its images and caches"
	if err := confirmName(cmd, force, "org", name, what); err != nil {
		return err
	}
	if err := removal.Remove(); err != nil {
		return err
	}
	ui.New(cmd.OutOrStdout()).Step("Removed", "org "+name, "")
	return nil
}

// newInitCommands builds `caspian init`.
func newInitCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	initCmd := &cobra.Command{
		Use: "init",
		Short: "Create a commented caspian.yaml and a .gitignore here, and a caspian folder with a default " +
			"image/Containerfile and an AGENTS.md",
		Args: cli.MaxArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := g.projectDir()
			if err != nil {
				return err
			}
			home, err := g.home()
			if err != nil {
				return err
			}
			written, err := config.Init(home, dir, g.org)
			for _, path := range written {
				ui.New(cmd.OutOrStdout()).Step("Written", home.Short(path), "")
			}
			if err != nil {
				return err
			}
			// The project's schema for editors, which caspian.yaml names.
			if merged, err := config.Load(config.Options{Dir: dir, Org: g.org, Home: home}); err == nil {
				writeProjectSchema(cmd.ErrOrStderr(), dir, merged)
			}
			return nil
		},
	}
	commands = append(commands, initCmd)

	return commands
}
