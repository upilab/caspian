// The `caspian config` commands: show, defaults and check.
//
// show prints the merged configuration of the project in the current folder or -C, defaults the
// built-in defaults.yaml and modules, and check loads every instance's configuration.
//
// Key responsibilities:
//
//   - show: the merged configuration of the project or one of its instances, with the origin of
//     each value, then its warnings, those of its secrets included, such as a secret that it uses
//     and that no folder defines; --raw prints each entry's parts before they are built.
//   - defaults: the built-in defaults.yaml, then each built-in modules file under its name.
//   - check: loads every instance's configuration and its secrets, refusing a secret that does not
//     exist; then prints each warning and file once, and warns while limits.memory is not set.
//   - Helpers: loading the configuration of the project in the current folder or -C, of one
//     instance or all of them, and maxArgs, which makes too many arguments a usage error.

package main

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"

	"caspian/internal/cli"
	"caspian/internal/config"
	"caspian/internal/scheduler"
	"caspian/internal/secrets"
	"caspian/internal/ui"
)

// newConfigCommands builds `caspian config` and its subcommands.
func newConfigCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	configCmd := &cobra.Command{Use: "config", Short: "Show and check the configuration"}

	var raw bool
	showCmd := &cobra.Command{
		Use:   "show [name]",
		Short: "Print the merged configuration and the origin of each value",
		Args:  cli.MaxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			instance := ""
			if len(args) == 1 {
				instance = args[0]
			}
			merged, err := loadConfig(g, instance, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			// The secrets are checked as check does, so that a secret the configuration uses and
			// that is not stored is said here too; the configuration is shown all the same.
			warnings := slices.Clone(merged.Warnings)
			store, secretsErr := secrets.ForProject(merged.Config)
			if secretsErr == nil {
				warnings = append(warnings, store.Warnings...)
			}
			// The warnings come after the configuration, where a long text does not hide them.
			show := merged.Show
			if raw {
				show = merged.ShowRaw
			}
			if err := show(cmd.OutOrStdout()); err != nil {
				return err
			}
			warn(cmd.ErrOrStderr(), warnings)
			if secretsErr != nil {
				warnError(cmd.ErrOrStderr(), secretsErr)
			}
			return nil
		},
	}
	showCmd.Flags().BoolVar(&raw, "raw", false, "print each entry's parts before they are built")
	configCmd.AddCommand(showCmd)

	defaultsCmd := &cobra.Command{
		Use:   "defaults",
		Short: "Print the built-in defaults.yaml and modules",
		Args:  cli.MaxArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			if _, err := fmt.Fprintf(out, "# ---- defaults.yaml ----\n%s", config.Defaults()); err != nil {
				return err
			}
			for _, f := range config.BuiltInModules() {
				if _, err := fmt.Fprintf(out, "\n# ---- modules/%s ----\n%s", f.Name, f.Content); err != nil {
					return err
				}
			}
			return nil
		},
	}
	configCmd.AddCommand(defaultsCmd)

	checkCmd := &cobra.Command{
		Use:   "check",
		Short: "Validate all files involved, every instance's included, and that the secrets used exist",
		Args:  cli.MaxArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The project first, which also brings its schema for editors up
			// to date, then main and each declared instance.
			if _, err := loadConfig(g, "", cmd.ErrOrStderr()); err != nil {
				return err
			}
			all, err := loadInstances(g)
			if err != nil {
				return err
			}
			// Each instance repeats the project's files and warnings; each
			// is shown once.
			var warnings, files []string
			addNew := func(list *[]string, items []string) {
				for _, item := range items {
					if !slices.Contains(*list, item) {
						*list = append(*list, item)
					}
				}
			}
			for _, merged := range all {
				store, err := secrets.ForProject(merged.Config)
				if err != nil {
					if len(all) > 1 { // the instance matters when the project has more than main
						err = fmt.Errorf("instance %s: %w", merged.Instance, err)
					}
					return err
				}
				addNew(&warnings, merged.Warnings)
				addNew(&warnings, store.Warnings)
				addNew(&files, merged.Files())
			}
			warn(cmd.ErrOrStderr(), warnings)
			if err := scheduler.RequireLimit(all[0].Config.Limits.Memory); err != nil {
				warn(cmd.ErrOrStderr(), []string{err.Error()})
			}
			home, err := g.home()
			if err != nil {
				return err
			}
			p := ui.New(cmd.OutOrStdout())
			for _, file := range files {
				p.Status(ui.Green, "ok", home.Short(file), "")
			}
			return nil
		},
	}
	configCmd.AddCommand(checkCmd)

	commands = append(commands, configCmd)

	return commands
}

// loadConfig loads the configuration of the project in the current folder or
// -C. The project's own, with no instance, also brings its schema for editors
// up to date; out gets the warning when that fails.
func loadConfig(g *globals, instance string, out io.Writer) (*config.Merged, error) {
	dir, err := g.projectDir()
	if err != nil {
		return nil, err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	home, err := g.home()
	if err != nil {
		return nil, err
	}
	merged, err := config.Load(config.Options{Dir: dir, Org: g.org, Instance: instance, Home: home})
	if err == nil && instance == "" {
		writeProjectSchema(out, dir, merged)
	}
	return merged, err
}

// loadInstances loads the configuration of every instance the project in the
// current folder (or -C) declares: main first, then the others that its files
// declare, by name. The first that does not load is the error.
func loadInstances(g *globals) ([]*config.Merged, error) {
	dir, err := g.projectDir()
	if err != nil {
		return nil, err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	home, err := g.home()
	if err != nil {
		return nil, err
	}
	return config.LoadAll(config.Options{Dir: dir, Org: g.org, Home: home})
}

// writeProjectSchema writes the project's own schema for editors, .caspian.schema.json in the
// caspian folder of its setup repository. A failure only warns: the schema is for editors and
// decides nothing.
func writeProjectSchema(out io.Writer, dir string, merged *config.Merged) {
	if err := merged.WriteProjectSchema(dir, secrets.Names(merged.Config)); err != nil {
		warn(out, []string{"the project's schema for editors: " + err.Error()})
	}
}
