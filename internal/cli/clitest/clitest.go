// Package clitest compares a program's commands with the page that describes them.
//
// Caspian's two programs share it: each has its commands in the user documentation's reference,
// written by hand, and a test that this package makes short. Only tests import it.
package clitest

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"caspian"
)

var (
	// commandRow is a row of a table whose first column is a command.
	commandRow = regexp.MustCompile("(?m)^\\| `([^`]+)` \\|(.*)$")
	flagName   = regexp.MustCompile(`--([a-z][a-z-]+)`)
)

// CheckReference fails when the page misses a command or an option that root's help shows, or
// names one that root does not have. A command is a table row that starts with it, and its options
// are in that row.
func CheckReference(t *testing.T, root *cobra.Command) {
	t.Helper()
	const file = "doc/cli.md"
	content, err := caspian.Documentation.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	page := string(content)
	rows := map[string]string{}
	for _, m := range commandRow.FindAllStringSubmatch(page, -1) {
		if path := commandPath(m[1]); path == root.Name() || strings.HasPrefix(path, root.Name()+" ") {
			rows[path] = m[2]
		}
	}
	root.PersistentFlags().VisitAll(func(f *pflag.Flag) {
		if !f.Hidden && !strings.Contains(page, "--"+f.Name) {
			t.Errorf("%s does not have the option --%s of every command", file, f.Name)
		}
	})
	for _, cmd := range leaves(root) {
		row, ok := rows[cmd.CommandPath()]
		if !ok {
			t.Errorf("%s has no table row for `%s`", file, cmd.CommandPath())
			continue
		}
		delete(rows, cmd.CommandPath())
		var named []string
		for _, m := range flagName.FindAllStringSubmatch(row, -1) {
			named = append(named, m[1])
			if cmd.Flags().Lookup(m[1]) == nil {
				t.Errorf("%s: `%s` has no option --%s", file, cmd.CommandPath(), m[1])
			}
		}
		cmd.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
			if !f.Hidden && f.Name != "help" && !slices.Contains(named, f.Name) {
				t.Errorf("%s does not have the option --%s of `%s`", file, f.Name, cmd.CommandPath())
			}
		})
	}
	for path := range rows {
		t.Errorf("%s has a row for `%s`, which does not exist", file, path)
	}
}

// commandPath returns the words of a command before its arguments.
func commandPath(command string) string {
	words := strings.Fields(command)
	if i := slices.IndexFunc(words, func(w string) bool { return strings.ContainsAny(w[:1], "[<-") }); i >= 0 {
		words = words[:i]
	}
	return strings.Join(words, " ")
}

// leaves returns the commands under cmd that help shows and that do something themselves.
func leaves(cmd *cobra.Command) []*cobra.Command {
	var all []*cobra.Command
	for _, c := range cmd.Commands() {
		switch {
		case !c.IsAvailableCommand():
		case c.HasAvailableSubCommands():
			all = append(all, leaves(c)...)
		default:
			all = append(all, c)
		}
	}
	return all
}
