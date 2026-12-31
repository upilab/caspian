// The `caspian image` commands: build, ls and rm.
//
// Images are stored by org, name and version. A forced build says which instances it recreates on
// the rebuilt version, and the image store uses this machine's paths.
//
// Key responsibilities:
//
//   - build: builds the version in caspian.yaml in the builder VM, for the project in the current
//     folder or a named one, after recording its setup repository.
//   - Forced build: first lists the instances on that version; stops them just before the swap,
//     with a new overlay, and starts again those that ran.
//   - ls: the images with their hash, build ID, size, build time and number of instances.
//   - rm: deletes an image that no instance uses.

package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"caspian/internal/cli"
	"caspian/internal/config"
	"caspian/internal/image"
	"caspian/internal/instance"
	"caspian/internal/selfupdate"
	"caspian/internal/ui"
)

// newImageCommands builds `caspian image` and its subcommands.
func newImageCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	imageCmd := &cobra.Command{Use: "image", Short: "Build, list and remove project images"}

	var force, noCache bool
	buildCmd := &cobra.Command{
		Use:   "build [project]",
		Short: "Build the image version in caspian.yaml from its Containerfile in the builder VM",
		Args:  cli.MaxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The project of this folder, or one named project or
			// org.project from its recorded setup repository.
			project := ""
			if len(args) == 1 {
				project = args[0]
			}
			pm, err := projectManager(g, project, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			merged, home := pm.Merged, pm.Home
			c := merged.Config
			if err := instance.RecordProject(c.Paths, c.Org, c.Project.Name, pm.SetupDir); err != nil {
				return err
			}
			manifest, err := selfupdate.Current()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			start := time.Now()
			opts := image.BuildOptions{
				Config: merged.Config, Home: home, Manifest: manifest, Force: force, NoCache: noCache,
				Caspian: version, Output: out,
			}
			// A forced build replaces the version under the instances that use
			// it: they stop just before the swap and get a new overlay after.
			// Those that were in the background start again.
			var users []target
			background := map[instance.ID]bool{}
			// Each stopped instance keeps the lock of its starts until the build is over and
			// those of the background run again.
			var releases []func()
			defer func() {
				for _, release := range releases {
					release()
				}
			}()
			if force {
				if users, err = imageUsers(g, merged.Config, out); err != nil {
					return err
				}
				opts.BeforeReplace = func() error {
					// The instances on the version now, under the build's lock,
					// including any created while the build ran.
					if users, err = imageUsersQuiet(g, merged.Config, out); err != nil {
						return err
					}
					for _, u := range users {
						var release func()
						background[u.id], release, err = u.m.StopForRebuild(cmd.Context(), u.id)
						releases = append(releases, release)
						if err != nil {
							return err
						}
					}
					return nil
				}
			}
			info, err := image.Build(cmd.Context(), opts)
			if err != nil {
				return err
			}
			// Every instance that was in the background starts again, even when one of
			// them fails. The others start with their next connection.
			var failed []error
			for _, u := range users {
				if err := u.m.AfterRebuild(cmd.Context(), u.id, background[u.id]); err != nil {
					failed = append(failed, fmt.Errorf("%s: %w", u.id, err))
				}
			}
			if len(failed) > 0 {
				return errors.Join(failed...)
			}
			ui.New(out).Done(fmt.Sprintf("%s built in %s", info.Ref(), time.Since(start).Round(time.Second)))
			return nil
		},
	}
	buildCmd.Flags().BoolVar(&force, "force", false, "build an existing version again; the instances on it are "+
		"recreated on the new build, keeping /work and the home")
	buildCmd.Flags().BoolVar(&noCache, "no-cache", false, "build every step again instead of reusing the build "+
		"cache, so packages come fresh")
	imageCmd.AddCommand(buildCmd)

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List images (org/name:version, Containerfile hash, build ID, size, in use)",
		Args:  cli.MaxArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := imageStore(g)
			if err != nil {
				return err
			}
			infos, err := store.List()
			if err != nil {
				return err
			}
			// The build ID comes from the builder VM: ui.Table cleans every cell.
			table := ui.Table{Header: []string{"IMAGE", "HASH", "BUILD ID", "SIZE", "BUILT", "USED BY"}}
			for _, info := range infos {
				users, err := store.UsedBy(info.Ref())
				if err != nil {
					return err
				}
				buildID := strings.TrimPrefix(info.ImageID, "sha256:")
				if buildID == "" {
					buildID = "-"
				}
				table.Add(ui.Cell{Text: info.Ref().String()}, ui.Cell{Text: fmt.Sprintf("%.12s", info.Hash)},
					ui.Cell{Text: fmt.Sprintf("%.12s", buildID)}, ui.Cell{Text: fmt.Sprintf("%d MB", info.Size>>20)},
					ui.Cell{Text: info.Built.Local().Format(time.DateTime)},
					ui.Cell{Text: fmt.Sprintf("%d instances", len(users))})
			}
			ui.New(cmd.OutOrStdout()).Write(table)
			return nil
		},
	}
	imageCmd.AddCommand(lsCmd)

	rmCmd := &cobra.Command{
		Use:   "rm <ref>",
		Short: "Delete an image not used by any instance (name:version or org/name:version)",
		Args:  cli.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := imageStore(g)
			if err != nil {
				return err
			}
			org := g.org
			if org == "" {
				if merged, err := loadConfig(g, "", cmd.ErrOrStderr()); err == nil {
					org = merged.Config.Org
				}
			}
			ref, err := image.ParseRef(args[0], org)
			if err != nil {
				return err
			}
			if err := store.Remove(ref); err != nil {
				return err
			}
			ui.New(cmd.OutOrStdout()).Step("Removed", ref.String(), "")
			return nil
		},
	}
	imageCmd.AddCommand(rmCmd)

	commands = append(commands, imageCmd)

	return commands
}

// imageStore returns the image store, with the paths of the project in the
// current folder, which are this machine's, or this machine's outside a
// project.
func imageStore(g *globals) (image.Store, error) {
	merged, err := loadConfig(g, "", io.Discard)
	if err == nil {
		return image.Store{Paths: merged.Config.Paths}, nil
	}
	if !errors.Is(err, config.ErrNoProject) {
		return image.Store{}, err
	}
	home, err := g.home()
	if err != nil {
		return image.Store{}, err
	}
	paths, err := config.HostPaths(home)
	return image.Store{Paths: paths}, err
}

// imageUsersQuiet returns the instances on the image version of a project's
// caspian.yaml, each with its project's manager, without the plan.
func imageUsersQuiet(g *globals, c config.Config, out io.Writer) ([]target, error) {
	ref, err := image.ParseRef(c.Project.Image, c.Org)
	if err != nil {
		return nil, err
	}
	names, err := image.Store{Paths: c.Paths}.UsedBy(ref)
	if err != nil {
		return nil, err
	}
	var users []target
	for _, name := range names {
		m, id, err := findInstanceWith(g, name, out, lookup{tolerant: true})
		if err != nil {
			return nil, err
		}
		users = append(users, target{m, id})
	}
	return users, nil
}

// imageUsers returns the instances on the image version of a project's
// caspian.yaml, each with its own project's manager, and says what a forced
// build does to them.
func imageUsers(g *globals, c config.Config, out io.Writer) ([]target, error) {
	ref, err := image.ParseRef(c.Project.Image, c.Org)
	if err != nil {
		return nil, err
	}
	users, err := imageUsersQuiet(g, c, out)
	if err != nil {
		return nil, err
	}
	// What the build does to them comes first, as a plan.
	if len(users) > 0 {
		p := ui.New(out)
		p.Line(fmt.Sprintf("Building %s again. Afterwards, these instances are recreated on it", p.Paint(ui.Bold,
			ref.String())))
		p.Note("(their changes outside /work and the home are lost):")
		for _, u := range users {
			state := p.Paint(ui.Dim, "stopped")
			if _, running := instance.Running(instance.DirsOf(u.m.Config.Paths, u.id)); running {
				state = p.Paint(ui.Green, "running")
			}
			p.Line("  " + p.Paint(ui.Bold, u.id.String()) + "   " + state)
		}
		p.Line("")
	}
	return users, nil
}
