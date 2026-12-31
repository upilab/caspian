// Help in Caspian's output style, for the commands of caspian and of caspian-guest.
//
// Help reads like the rest of Caspian's output, after cargo's and uv's: headings in bold green,
// command and option names in bold cyan, placeholders and the commands to copy in cyan, and
// descriptions wrapped to the terminal's width. Piped, or with NO_COLOR set, it is plain text, as
// scripts expect; piped, it is not wrapped either.
//
// Key responsibilities:
//
//   - Help: a command's description, then its usage; the usage alone follows a usage error.
//   - Usage: the usage line, the commands by group, the command's options and the global ones.

package cli

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"

	"caspian/internal/ui"
)

// WriteHelp writes a command's help: its description, then its usage.
func WriteHelp(w io.Writer, cmd *cobra.Command) {
	for _, line := range wrap(cmp.Or(cmd.Long, cmd.Short), helpWidth(w)) {
		_, _ = fmt.Fprintln(w, line)
	}
	_, _ = fmt.Fprintln(w)
	WriteUsage(w, cmd)
}

// WriteUsage writes a command's usage line, its commands by group, its
// options and the global ones, and how to get a subcommand's help.
func WriteUsage(w io.Writer, cmd *cobra.Command) {
	p := ui.New(w)
	width := helpWidth(w)
	_, _ = fmt.Fprintf(w, "%s %s\n", p.Paint(ui.Green, "Usage:"), usageLine(p, cmd))

	// The commands: by group, in the groups' order, then those in none.
	var available []*cobra.Command
	for _, c := range cmd.Commands() {
		if c.IsAvailableCommand() {
			available = append(available, c)
		}
	}
	column := 0
	for _, c := range available {
		column = max(column, len(c.Name()))
	}
	sections := append(slices.Clone(cmd.Groups()), &cobra.Group{Title: "Commands:"})
	for _, group := range sections {
		var rows [][2]string
		for _, c := range available {
			if c.GroupID == group.ID {
				rows = append(rows, [2]string{c.Name(), c.Short})
			}
		}
		writeRows(w, p, width, group.Title, column, rows)
	}

	// The options: the command's own, then those every command takes, in
	// the order they were defined, which ends with --help and --version.
	cmd.Flags().SortFlags = false
	local, global := flagRows(cmd.LocalFlags()), flagRows(cmd.InheritedFlags())
	column = 0
	for _, row := range append(slices.Clone(local), global...) {
		column = max(column, utf8.RuneCountInString(row[0]))
	}
	writeRows(w, p, width, "Options:", column, local)
	writeRows(w, p, width, "Global options:", column, global)

	if cmd.HasAvailableSubCommands() {
		_, _ = fmt.Fprintln(w)
		p.Line(fmt.Sprintf("Run `%s <command> --help` for a command's options.", cmd.CommandPath()))
	}
}

// usageLine returns how a command is called, with its options before its
// arguments, as cargo writes it: `caspian rm [options] <name>`.
func usageLine(p *ui.Printer, cmd *cobra.Command) string {
	rest := "[options]"
	if cmd.HasAvailableSubCommands() {
		rest += " <command>"
	} else if _, args, ok := strings.Cut(cmd.Use, " "); ok {
		rest += " " + args
	}
	return p.Paint(ui.Cyan, cmd.CommandPath()) + " " + p.Paint(ui.Command, rest)
}

// flagRows returns the label and description of each visible flag: its
// short and long names and its placeholder, and its usage, starting with a
// capital and ending with a default other than the zero one.
func flagRows(flags *pflag.FlagSet) [][2]string {
	var rows [][2]string
	flags.VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			return
		}
		placeholder, usage := pflag.UnquoteUsage(f)
		label := "    --" + f.Name
		if f.Shorthand != "" {
			label = "-" + f.Shorthand + ", --" + f.Name
		}
		if f.Value.Type() != "bool" {
			label += " <" + placeholder + ">"
		}
		if f.Name == "help" {
			usage = "show this help"
		}
		if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "0" && f.DefValue != "[]" {
			usage += " (default " + f.DefValue + ")"
		}
		rows = append(rows, [2]string{label, capitalize(usage)})
	})
	return rows
}

// writeRows writes a heading and its rows: a name, in a column of the given
// width, and its description, wrapped to the width with a hanging indent.
// A placeholder in a name, such as <dir>, is painted apart. No rows, no
// heading.
func writeRows(w io.Writer, p *ui.Printer, width int, title string, column int, rows [][2]string) {
	if len(rows) == 0 {
		return
	}
	_, _ = fmt.Fprintf(w, "\n%s\n", p.Paint(ui.Green, title))
	for _, row := range rows {
		name, placeholder, _ := strings.Cut(row[0], " <")
		label := p.Paint(ui.Cyan, name)
		if placeholder != "" {
			label += " " + p.Paint(ui.Command, "<"+placeholder)
		}
		pad := strings.Repeat(" ", column-utf8.RuneCountInString(row[0]))
		indent := strings.Repeat(" ", column+4)
		for i, line := range wrap(row[1], width-len(indent)) {
			if i == 0 {
				_, _ = fmt.Fprintf(w, "  %s%s  %s\n", label, pad, line)
			} else {
				_, _ = fmt.Fprintf(w, "%s%s\n", indent, line)
			}
		}
	}
}

// helpWidth returns the width help wraps to: the terminal's, or 0, no
// wrapping, when w is not a terminal.
func helpWidth(w io.Writer) int {
	f, ok := w.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return 0
	}
	width, _, err := term.GetSize(int(f.Fd()))
	if err != nil {
		return 0
	}
	return width
}

// wrap splits text into lines of at most width characters, between words; a
// width of 0 or less keeps it on one line. A word longer than the width
// gets a line of its own.
func wrap(text string, width int) []string {
	if width <= 0 {
		return []string{text}
	}
	var lines []string
	line := ""
	for _, word := range strings.Fields(text) {
		switch {
		case line == "":
			line = word
		case utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) <= width:
			line += " " + word
		default:
			lines = append(lines, line)
			line = word
		}
	}
	return append(lines, line)
}

// capitalize starts text with a capital letter.
func capitalize(text string) string {
	r, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(r)) + text[size:]
}
