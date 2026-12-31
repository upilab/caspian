// `caspian cleanup`: removes what Caspian no longer needs on this machine.
//
// It prints one line per thing it removed and per thing it kept back, with the reason, then the
// space it freed. `caspian self-update` runs the new binary's cleanup after an update, which prints
// only what it removed.
//
// Key responsibilities:
//
//   - Command: `caspian cleanup` with --dry-run, which lists what would go and removes nothing,
//     and the hidden --after-update; internal/instance decides what goes ([instance.Cleanup]).
//   - Report: each thing removed with its size, each thing kept back with its reason, then the
//     space freed; after an update, only what was removed.
//   - Schemas: after an update, the new release's schemas for editors, the projects' included.

package main

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"caspian"
	"caspian/internal/cli"
	"caspian/internal/config"
	"caspian/internal/instance"
	"caspian/internal/selfupdate"
	"caspian/internal/state"
	"caspian/internal/ui"
)

// newCleanupCommands builds `caspian cleanup`.
func newCleanupCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	var dryRun, afterUpdate bool
	cleanupCmd := &cobra.Command{
		Use: "cleanup",
		Short: "Remove old component versions, unused images and the folders of orgs that no longer exist; " +
			"instances stay",
		Args: cli.MaxArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cleanup(cmd, g, dryRun, afterUpdate)
		},
	}
	cleanupCmd.Flags().BoolVar(&dryRun, "dry-run", false, "list what would be removed, and remove nothing")
	cleanupCmd.Flags().BoolVar(&afterUpdate, afterUpdateFlag, false, "print only what was removed")
	_ = cleanupCmd.Flags().MarkHidden(afterUpdateFlag)
	commands = append(commands, cleanupCmd)

	return commands
}

// afterUpdateFlag is the hidden flag with which `caspian self-update` runs
// the new binary's cleanup, which also writes the new release's schemas for
// editors: what it keeps back, a later update removes.
const afterUpdateFlag = "after-update"

// cleanup runs the cleanup and prints what it removed and kept, and the
// space freed.
func cleanup(cmd *cobra.Command, g *globals, dryRun, afterUpdate bool) error {
	home, err := g.home()
	if err != nil {
		return err
	}
	paths, err := config.HostPaths(home)
	if err != nil {
		return err
	}
	manifest, err := selfupdate.Current()
	if err != nil {
		return err
	}
	if afterUpdate {
		// The new release's schemas, for editors: Caspian's own, and the
		// schema of each project that Caspian knows. Then its documentation.
		if err := config.WriteSchemas(home); err != nil {
			return err
		}
		writeProjectSchemas(cmd.ErrOrStderr(), home, paths)
		if err := caspian.WriteDocumentation(home.Dir); err != nil {
			return err
		}
	}
	items, err := instance.Cleanup(home, paths, manifest, dryRun)
	if err != nil {
		return err
	}
	p := ui.New(cmd.OutOrStdout())
	verb := "Removed"
	if dryRun {
		verb = "Would remove"
	}
	var freed int64
	removed := 0
	for _, item := range items {
		switch {
		case item.Removed:
			removed++
			freed += item.Size
			p.Step(verb, item.Subject, item.Detail+", "+sizeText(item.Size))
		case !afterUpdate:
			p.Status(ui.Yellow, "Kept", item.Subject, item.Detail)
		}
	}
	switch {
	case afterUpdate:
	case removed == 0:
		p.Done("Nothing to clean up.")
	case dryRun:
		p.Done(fmt.Sprintf("%s would be freed; `caspian cleanup` removes it.", sizeText(freed)))
	default:
		p.Done(fmt.Sprintf("%s freed.", sizeText(freed)))
	}
	return nil
}

// sizeText writes the space something takes, as humanBytes does, and "less
// than 1 MB" for less.
func sizeText(n int64) string {
	if n < 1<<20 {
		return "less than 1 MB"
	}
	return humanBytes(n)
}

// writeProjectSchemas brings the schema for editors of every project that Caspian knows up to date
// with this release. A project whose setup repository is gone, or whose configuration does not
// load, keeps its schema: a command in it says why.
func writeProjectSchemas(out io.Writer, home state.Home, paths state.Paths) {
	projects, err := instance.Projects(paths, "")
	if err != nil {
		return
	}
	for _, p := range projects {
		dir, err := instance.ProjectFolder(paths, p[0], p[1])
		if err != nil {
			continue
		}
		merged, err := config.Load(config.Options{Dir: dir, Home: home})
		if err != nil || merged.Config.Org != p[0] || merged.Config.Project.Name != p[1] {
			continue
		}
		writeProjectSchema(out, dir, merged)
	}
}
