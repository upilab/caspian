// Package cli gives Caspian's programs, caspian on the host and caspian-guest in the VM, the same
// command line: help, usage errors and error messages.
//
// Key responsibilities:
//
//   - Usage errors: a wrong command line ([Usage]) exits with 2 and says where the command's help
//     is, without the whole usage.
//   - Setup: help in Caspian's style, a wrong flag, an unknown command and a missing or mistyped
//     subcommand as usage errors, and no help command ([Setup]); the checks of the number of
//     arguments ([ExactArgs], [MaxArgs]).
//   - Errors: "error: <message>" with what to do, as internal/ui writes them ([Report]).
package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"caspian/internal/ui"
)

// usageError marks a wrong command line, which exits with code 2.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }

func (e usageError) Unwrap() error { return e.err }

// Usage marks err as a wrong command line.
func Usage(err error) error { return usageError{err} }

// IsUsage reports whether err is a wrong command line.
func IsUsage(err error) bool {
	var usage usageError
	return errors.As(err, &usage)
}

// Setup gives root and its commands Caspian's command line: help in
// Caspian's style (see WriteHelp), and a wrong flag, an unknown command or a
// missing or mistyped subcommand as a usage error. It is called after the
// commands are added.
func Setup(root *cobra.Command) {
	root.SilenceErrors, root.SilenceUsage = true, true
	root.CompletionOptions.DisableDefaultCmd = true
	root.Args = func(_ *cobra.Command, args []string) error {
		if len(args) > 0 {
			return Usage(fmt.Errorf("unknown command %q", args[0]))
		}
		return nil
	}
	if root.Run == nil && root.RunE == nil {
		root.RunE = func(*cobra.Command, []string) error { return Usage(errors.New("a command is required")) }
	}
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return Usage(err) })
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) { WriteHelp(cmd.OutOrStdout(), cmd) })
	root.SetUsageFunc(func(cmd *cobra.Command) error {
		WriteUsage(cmd.OutOrStderr(), cmd)
		return nil
	})
	// --help is the help; a help command would be one more to list.
	root.SetHelpCommand(&cobra.Command{Hidden: true})
	for _, c := range root.Commands() {
		c.SetFlagErrorFunc(root.FlagErrorFunc())
		RequireSubcommand(c)
	}
}

// RequireSubcommand makes a group command, such as `caspian image`, refuse
// a missing or mistyped subcommand as a usage error (exit code 2), as the
// root command does, instead of printing help and exiting 0.
func RequireSubcommand(c *cobra.Command) {
	if !c.HasSubCommands() || c.Run != nil || c.RunE != nil {
		return
	}
	c.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return Usage(fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath()))
		}
		return Usage(fmt.Errorf("%q needs a command", cmd.CommandPath()))
	}
	for _, sub := range c.Commands() {
		RequireSubcommand(sub)
	}
}

// ExactArgs requires exactly n arguments; anything else is a usage error.
func ExactArgs(n int) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) != n {
			return Usage(fmt.Errorf("want %d arguments, got %d", n, len(args)))
		}
		return nil
	}
}

// MaxArgs accepts at most n arguments; more is a usage error.
func MaxArgs(n int) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) > n {
			return Usage(fmt.Errorf("too many arguments: %v", args))
		}
		return nil
	}
}

// HelpHint says where a command's help is, after a wrong command line.
func HelpHint(cmd *cobra.Command) string {
	if cmd.HasAvailableSubCommands() {
		return fmt.Sprintf("run `%s --help` to see its commands", cmd.CommandPath())
	}
	return fmt.Sprintf("run `%s --help` to see how to use it", cmd.CommandPath())
}

// Report writes the error of cmd, the command that ran or failed, to stderr
// and returns the exit code: 2 for a wrong command line, which says where the
// command's help is, and 1 otherwise.
func Report(stderr io.Writer, cmd *cobra.Command, err error) int {
	if IsUsage(err) {
		ui.New(stderr).Error(ui.WithHelp(err, HelpHint(cmd)))
		return 2
	}
	ui.New(stderr).Error(err)
	return 1
}
