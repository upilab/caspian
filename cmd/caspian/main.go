// Command caspian is the host CLI that runs AI coding agents in micro-VMs.
//
// Secrets stay on the host. This file builds the root command and its global options; each group of
// commands has its own file and calls one function in internal/.
//
// Key responsibilities:
//
//   - Root: the global options -C, --org and -v, the version, and the commands in the groups of
//     `caspian --help`.
//   - Exit codes: 0 on success, 1 when a command failed, 2 for a wrong command line, 130 after
//     Ctrl-C, or a command's own, as `caspian shell <name> -- <command>` returns.
//   - Ctrl-C: the first cancels the command's context, a second quits at once, and the terminal
//     is restored.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"caspian/internal/cli"
	"caspian/internal/config"
	"caspian/internal/state"
	"caspian/internal/ui"
)

// version is the release version, set at build time with
// -ldflags "-X main.version=<version>".
var version = "dev"

// globals holds the global options.
type globals struct {
	// dir is -C: run as if started in this folder.
	dir string
	// org is --org: select an org explicitly.
	org string
	// verbose is -v.
	verbose bool
}

// exitCode makes caspian exit with a command's own exit code, as
// `caspian shell <name> -- <command>` does, without a message.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit code %d", int(e)) }

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes the command line in args, writes its output to stdout and
// stderr, and returns the process exit code: 0 on success, 1 when the command
// failed and 2 for a wrong command line, which says where the help is.
func run(args []string, stdout, stderr io.Writer) int {
	// Files Caspian writes for the developer say which version wrote them.
	config.Generator = "caspian " + displayVersion(version)
	root := newRoot(stdout, stderr)
	root.SetArgs(args)
	// A prompt that Ctrl-C ended may leave the terminal without echo.
	restore := saveTerminal(os.Stdin)
	defer restore()
	ctx, interrupted, stop := interrupts(stderr, func() {
		restore()
		_, _ = fmt.Fprintln(stderr, "\nInterrupted.")
		os.Exit(interruptedCode)
	})
	defer stop()
	// cmd is the command that ran, or failed: its usage follows a usage error.
	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return 0
	}
	// A command that Ctrl-C stopped fails with whatever the stop caused, such
	// as a closed connection; Ctrl-C is the reason.
	if interrupted() {
		_, _ = fmt.Fprintln(stderr, "\nInterrupted.")
		return interruptedCode
	}
	var code exitCode
	if errors.As(err, &code) {
		return int(code)
	}
	// A wrong command line says what is wrong and where the command's help
	// is, not the whole usage.
	return cli.Report(stderr, cmd, err)
}

// interruptedCode is the exit code after Ctrl-C, as shells report it: 128
// plus SIGINT's number.
const interruptedCode = 130

// interruptNote is how long a command may take to stop after Ctrl-C before
// Caspian says how to quit at once.
const interruptNote = 2 * time.Second

// interrupts returns a context that the first Ctrl-C (or SIGTERM) cancels:
// every command watches it, stops what it started, such as a builder VM, and
// returns. Should the command still run a moment later, a note says that a
// second Ctrl-C quits at once; that one calls quit. interrupted reports
// whether a signal came; stop ends the handling.
func interrupts(stderr io.Writer, quit func()) (ctx context.Context, interrupted func() bool, stop func()) {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var got atomic.Bool
	go func() {
		select {
		case <-signals:
		case <-done:
			return
		}
		got.Store(true)
		cancel()
		note := time.AfterFunc(interruptNote, func() {
			ui.New(stderr).Note("\nStopping; press Ctrl-C again to quit at once.")
		})
		defer note.Stop()
		select {
		case <-signals:
			quit()
		case <-done:
		}
	}()
	return ctx, got.Load, func() {
		signal.Stop(signals)
		close(done)
		cancel()
	}
}

// saveTerminal returns a function that puts the terminal on f back in the
// state it has now; without a terminal, the function does nothing.
func saveTerminal(f *os.File) func() {
	state, err := term.GetState(int(f.Fd()))
	if err != nil {
		return func() {}
	}
	return func() { _ = term.Restore(int(f.Fd()), state) }
}

// newRoot builds the root command with every command group.
func newRoot(stdout, stderr io.Writer) *cobra.Command {
	g := &globals{}
	root := &cobra.Command{
		Use:     "caspian",
		Short:   "Run AI coding agents in isolated micro-VMs with secrets kept on the host.",
		Version: version,
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	// The first line is for scripts; the rest is for bug reports.
	cobra.AddTemplateFunc("versionDetails", versionDetails)
	root.SetVersionTemplate("caspian {{.Version}}\n{{versionDetails}}")
	flags := root.PersistentFlags()
	flags.StringVarP(&g.dir, "dir", "C", "", "run as if started in `dir`")
	flags.StringVar(&g.org, "org", "", "select the `org` explicitly")
	flags.BoolVarP(&g.verbose, "verbose", "v", false, "show more detail; with --help, also what runs behind "+
		"the scenes")
	// Every new<Topic>Commands function has the same shape: for each command,
	// its flag variables, the command, its flags, then it is added to the
	// list (or to its parent command); the list is returned.
	var commands []*cobra.Command
	commands = append(commands, newInstanceCommands(g)...)
	commands = append(commands, newFsCommands(g)...)
	commands = append(commands, newConfigCommands(g)...)
	commands = append(commands, newSecretCommands(g)...)
	commands = append(commands, newOrgCommands(g)...)
	commands = append(commands, newProjectCommands(g)...)
	commands = append(commands, newInitCommands(g)...)
	commands = append(commands, newImageCommands(g)...)
	commands = append(commands, newDoctorCommands(g)...)
	commands = append(commands, newSelfUpdateCommands(g)...)
	commands = append(commands, newCleanupCommands(g)...)
	commands = append(commands, newSetupCommands(g)...)
	commands = append(commands, newCompletionCommands(root)...)
	addGrouped(root, commands)
	addCompletions(root)
	// Help, usage errors and errors as caspian-guest has them (internal/cli);
	// Caspian's own completion command offers bash, zsh and fish only. With
	// -v, help also shows what it hides.
	cli.Setup(root)
	// --help and --version, as cobra adds them, ends the options.
	root.InitDefaultHelpFlag()
	root.InitDefaultVersionFlag()
	root.Flags().Lookup("version").Usage = "show the version, and the components' versions for bug reports"
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if g.verbose {
			showHidden(root, cmd)
		}
		cli.WriteHelp(cmd.OutOrStdout(), cmd)
		if cmd == root {
			ui.New(cmd.OutOrStdout()).Line("The documentation starts with ~/.caspian/README.md.")
		}
	})
	// The hidden help command needs a group, or help shows an empty
	// "Additional Commands" heading.
	root.SetHelpCommandGroupID("0")
	return root
}

// commandGroups orders `caspian --help` by topic; each visible command belongs
// to one group.
var commandGroups = []struct {
	title    string
	commands []string
}{
	{"Instances:", []string{"create", "start", "stop", "restart", "rm", "recreate", "shell", "status", "logs"}},
	{"Files (name:path syntax):", []string{"fs"}},
	{"Network:", []string{"net"}},
	{"Images:", []string{"image"}},
	{"Orgs, projects and secrets:", []string{"org", "project", "secret"}},
	{"Configuration:", []string{"init", "config", "doctor"}},
	{"Caspian itself:", []string{"setup", "self-update", "cleanup"}},
}

// addGrouped adds the commands to root in the order and groups of
// commandGroups; the hidden ones, which help never shows, come last.
func addGrouped(root *cobra.Command, commands []*cobra.Command) {
	// Help lists commands in the order they were added, not sorted.
	cobra.EnableCommandSorting = false
	byName := map[string]*cobra.Command{}
	for _, c := range commands {
		byName[c.Name()] = c
	}
	for i, group := range commandGroups {
		id := strconv.Itoa(i)
		root.AddGroup(&cobra.Group{ID: id, Title: group.title})
		for _, name := range group.commands {
			if c, ok := byName[name]; ok {
				c.GroupID = id
				root.AddCommand(c)
				delete(byName, name)
			}
		}
	}
	for _, c := range commands {
		if _, left := byName[c.Name()]; left {
			root.AddCommand(c)
		}
	}
}

// projectDir returns the setup repository folder: -C, or the current folder.
func (g *globals) projectDir() (string, error) {
	if g.dir != "" {
		return g.dir, nil
	}
	return os.Getwd()
}

// home returns ~/.caspian.
func (g *globals) home() (state.Home, error) {
	return state.DefaultHome()
}

// warn writes warnings to stderr.
func warn(w io.Writer, warnings []string) {
	p := ui.New(w)
	for _, text := range warnings {
		p.Warn(text)
	}
}

// warnError writes an error as a warning, with its help when it has one.
func warnError(w io.Writer, err error) {
	var help ui.HelpError
	if errors.As(err, &help) && help.Help != "" {
		ui.New(w).Warn(err.Error(), strings.Split(help.Help, "\n")...)
		return
	}
	ui.New(w).Warn(err.Error())
}

// displayVersion writes a release's version with a "v" before it, as in
// v0.1.0; a development build's ("dev") stays as it is.
func displayVersion(v string) string {
	if v != "" && v[0] >= '0' && v[0] <= '9' {
		return "v" + v
	}
	return v
}
