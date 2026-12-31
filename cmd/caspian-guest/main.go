//go:build linux

// Command caspian-guest is the program that developers and agents run in the VM, and that image
// builds run too.
//
// It installs, updates and checks the AI tools (`caspian-guest tools`), and prints the welcome
// of an interactive login (`caspian-guest motd`). It comes with the release, in /opt/caspian, so
// it always has the host's version. Its help, usage errors and errors are the host CLI's
// (internal/cli).
//
// Key responsibilities:
//
//   - Commands: tools and motd, each calling internal/tools or internal/motd.
//   - Exit codes: 0 on success, 1 when a command failed, 2 for a wrong command line, which says
//     where the command's help is.
//   - Version: set at build time to match the caspian binary's.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"caspian/internal/cli"
	"caspian/internal/motd"
	"caspian/internal/tools"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes the command line in args and returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	root := newRoot(stdout, stderr)
	root.SetArgs(args)
	cmd, err := root.ExecuteC()
	if err == nil {
		return 0
	}
	return cli.Report(stderr, cmd, err)
}

// newRoot builds the root command with the tools and motd commands.
func newRoot(stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:   "caspian-guest",
		Short: "Caspian's program in the VM and in image builds: the AI tools and the welcome of a login.",
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	verbose := root.PersistentFlags().BoolP("verbose", "v", false,
		"with --help, also show what runs behind the scenes")
	// --version is the root's own flag, not cobra's, whose version template
	// would link text/template into the program: that keeps every exported
	// method, and the program in the initramfs grows by half.
	root.InitDefaultHelpFlag()
	showVersion := root.Flags().Bool("version", false, "show the version")
	root.RunE = func(cmd *cobra.Command, _ []string) error {
		if *showVersion {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "caspian-guest", version)
			return err
		}
		return cli.Usage(errors.New("a command is required"))
	}
	// Help lists commands in the order they were added; motd is hidden until
	// `-v --help`, as caspian's own behind-the-scenes commands are.
	cobra.EnableCommandSorting = false
	motdCmd := &cobra.Command{
		Use:    "motd",
		Short:  "Show the welcome of a login: the machine, and what needs attention",
		Hidden: true,
		Args:   cli.ExactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return motd.Show(cmd.OutOrStdout(), version)
		},
	}
	root.AddCommand(newToolsCommand(), motdCmd)
	cli.Setup(root)
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		if *verbose {
			showHidden(root, cmd, motdCmd)
		}
		cli.WriteHelp(cmd.OutOrStdout(), cmd)
	})
	return root
}

// showHidden makes help show what it hides, for `-v --help`: the behind-the-scenes
// commands in a group of their own, and any hidden flags. Help ends the command, so
// nothing is hidden again.
func showHidden(root, cmd *cobra.Command, behindTheScenes ...*cobra.Command) {
	if cmd == root {
		root.AddGroup(&cobra.Group{ID: "commands", Title: "Commands:"},
			&cobra.Group{ID: "behind-the-scenes", Title: "Used behind the scenes:"})
		for _, c := range root.Commands() {
			if c.IsAvailableCommand() {
				c.GroupID = "commands"
			}
		}
		for _, c := range behindTheScenes {
			c.Hidden, c.GroupID = false, "behind-the-scenes"
		}
	}
	cmd.Flags().VisitAll(func(f *pflag.Flag) { f.Hidden = false })
}

// newToolsCommand builds `caspian-guest tools` and its commands.
func newToolsCommand() *cobra.Command {
	toolsCmd := &cobra.Command{
		Use:   "tools",
		Short: "Install, update, list and change the configured tools",
		Long: "Install, update, list and change the tools that the configuration names, each with the commands it " +
			"depends on. Run `caspian-guest tools list` to see the available tools.",
	}
	// runner is the user's: the scripts run in the home, as the user.
	runner := func(cmd *cobra.Command) (tools.Runner, error) {
		home, err := os.UserHomeDir()
		return tools.Runner{Home: home, Version: version, Out: cmd.OutOrStdout(), Err: cmd.ErrOrStderr(),
			Env: os.Environ()}, err
	}
	round := func(command string) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, names []string) error {
			r, err := runner(cmd)
			if err != nil {
				return err
			}
			configured, err := tools.Here()
			if err != nil {
				return err
			}
			return r.Each(command, names, configured)
		}
	}
	toolsCmd.AddCommand(&cobra.Command{
		Use:   "install [tool...]",
		Short: "Install the tools named, or the configured ones, and what they depend on; installed ones stay",
		Long: "Install the tools named, or the configured ones, and what they depend on; installed ones stay " +
			"as they are. Run `caspian-guest tools list` to see the available tools.",
		Args:      toolArgs(nil),
		ValidArgs: tools.Names(),
		RunE:      round("install"),
	}, &cobra.Command{
		Use:       "update [tool...]",
		Short:     "Install the latest versions of the tools named, or of the configured ones",
		Args:      toolArgs(nil),
		ValidArgs: tools.Names(),
		RunE:      round("update"),
	}, &cobra.Command{
		Use:   "list",
		Short: "List the tools caspian-guest supports, with a short description of each",
		Args:  cli.ExactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			tools.List(cmd.OutOrStdout())
			return nil
		},
	}, &cobra.Command{
		Use:   "status",
		Short: "Show which tools are installed and which run your copy of their script",
		Args:  cli.ExactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := runner(cmd)
			if err != nil {
				return err
			}
			return r.Status()
		},
	})
	for _, c := range []struct {
		use, short string
		run        func(tools.Runner, string) error
	}{
		{"edit <tool>", "Copy a tool's script to ~/.caspian-guest/tools/, where you change it; the copy runs instead",
			tools.Runner.Edit},
		{"reset <tool>", "Delete your copy of a tool's script, so the built-in one runs again", tools.Runner.Reset},
		{"diff <tool>", "Show how your copy of a tool's script differs from the built-in one", tools.Runner.Diff},
	} {
		toolsCmd.AddCommand(&cobra.Command{
			Use:       c.use,
			Short:     c.short,
			Args:      toolArgs(cli.ExactArgs(1)),
			ValidArgs: tools.Names(),
			RunE: func(cmd *cobra.Command, args []string) error {
				r, err := runner(cmd)
				if err != nil {
					return err
				}
				return c.run(r, args[0])
			},
		})
	}
	return toolsCmd
}

// toolArgs checks the number of arguments with count, when there is one,
// and that each argument is a tool of caspian-guest's: anything else is a
// usage error.
func toolArgs(count cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if count != nil {
			if err := count(cmd, args); err != nil {
				return err
			}
		}
		for _, name := range args {
			if !tools.Supported(name) {
				return cli.Usage(fmt.Errorf("caspian-guest has no tool %s; run `caspian-guest tools list` to see them",
					name))
			}
		}
		return nil
	}
}
