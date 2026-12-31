// Package ui writes what Caspian tells the user, in one style.
//
// Every command writes through a [Printer]. Colors and markers are used only on a terminal and
// never with NO_COLOR set, so piped output stays plain for scripts.
//
// Key responsibilities:
//
//   - Steps: one line per step with its verb right-aligned in a column, green when done and cyan
//     while under way, with the details dimmed.
//   - Warnings and errors: warnings in yellow, errors in red, each with a help line that says what
//     to do ([WithHelp]).
//   - Commands: the commands to copy, written between backticks, in cyan.
//   - Safety: [Clean] replaces the control characters of text from a VM or a configuration file,
//     so it cannot retitle the window or write the clipboard.
package ui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// verbWidth is the width of the verb column.
const verbWidth = 12

// Style is how a piece of text is shown.
type Style int

// The styles.
const (
	Plain   Style = iota
	Bold          // names the user acts on
	Dim           // details
	Green         // done, running
	Cyan          // under way, commands to copy
	Yellow        // warnings, things that need attention
	Red           // errors
	Command       // a command to copy
)

// codes are the terminal colors of the styles.
var codes = map[Style]string{
	Bold: "\x1b[1m", Dim: "\x1b[2m", Green: "\x1b[1;32m", Cyan: "\x1b[1;36m", Yellow: "\x1b[1;33m",
	Red: "\x1b[1;31m", Command: "\x1b[36m",
}

// Printer writes styled lines to w.
type Printer struct {
	w     io.Writer
	color bool
}

// New returns a printer for w, with colors when w is a terminal and NO_COLOR
// is not set.
func New(w io.Writer) *Printer {
	return &Printer{w: w, color: colorFor(w)}
}

// NewWithColor returns a printer for w that uses colors or not, as given,
// for output whose colors are decided elsewhere, and for tests.
func NewWithColor(w io.Writer, color bool) *Printer {
	return &Printer{w: w, color: color}
}

// colorFor reports whether w gets colors.
func colorFor(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

// Color reports whether the printer uses colors.
func (p *Printer) Color() bool { return p.color }

// Clean replaces the control characters of text, other than line breaks and
// tabs, with "?": text that comes from a VM or a configuration file, such as
// a process's command line or an error quoting a value, then cannot retitle
// the window or write the clipboard. The printer's own colors are added
// after.
func Clean(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || (r >= 0x20 && r != 0x7f && (r < 0x80 || r > 0x9f)) {
			return r
		}
		return '?'
	}, text)
}

// Paint returns text in a style; plain text without colors.
func (p *Printer) Paint(s Style, text string) string {
	if !p.color || s == Plain || text == "" {
		return text
	}
	return codes[s] + text + "\x1b[0m"
}

// Bar draws a share as a line of cells: the part in use heavy, in green, in yellow from 70 % and
// in red from 90 %, and the rest light and dimmed. A share above 100 % fills the line. A negative
// percent is a share that is not known, drawn as dots.
func (p *Printer) Bar(percent, cells int) string {
	if percent < 0 {
		return p.Paint(Dim, strings.Repeat("·", cells))
	}
	style := Green
	switch {
	case percent >= 90:
		style = Red
	case percent >= 70:
		style = Yellow
	}
	filled := (min(percent, 100)*cells + 50) / 100
	return p.Paint(style, strings.Repeat("━", filled)) + p.Paint(Dim, strings.Repeat("╌", cells-filled))
}

// Commands paints the commands written between backticks in text; without
// colors the backticks stay, so the command still stands out.
func (p *Printer) Commands(text string) string {
	if !p.color {
		return text
	}
	parts := strings.Split(text, "`")
	if len(parts)%2 == 0 {
		return text // an unpaired backtick: leave the text as it is
	}
	var b strings.Builder
	for i, part := range parts {
		if i%2 == 1 {
			part = p.Paint(Command, part)
		}
		b.WriteString(part)
	}
	return b.String()
}

// Status writes a line with a verb in the verb column, in a style, a subject
// and a dimmed detail; Step and Doing are its usual forms.
func (p *Printer) Status(s Style, verb, subject, detail string) {
	line := p.Paint(s, fmt.Sprintf("%*s", verbWidth, verb)) + "  " + subject
	if detail != "" {
		// A step's detail is short: a command in it is painted, or shown
		// without its backticks when there are no colors.
		if !p.color {
			detail = strings.ReplaceAll(detail, "`", "")
		}
		line += "  " + p.Paint(Dim, p.Commands(detail))
	}
	_, _ = fmt.Fprintln(p.w, line)
}

// Step writes a step that is done: "     Started  organization1.project1.main  ssh ...".
func (p *Printer) Step(verb, subject, detail string) { p.Status(Green, verb, subject, detail) }

// Doing writes a step that is under way, whose result follows later.
func (p *Printer) Doing(verb, subject, detail string) { p.Status(Cyan, verb, subject, detail) }

// Warn writes a warning, and under it, dimmed, what to do about it.
func (p *Printer) Warn(text string, help ...string) {
	_, _ = fmt.Fprintf(p.w, "%s  %s\n", p.Paint(Yellow, fmt.Sprintf("%*s", verbWidth, "warning:")),
		p.Commands(Clean(text)))
	for _, h := range help {
		_, _ = fmt.Fprintf(p.w, "%*s  %s\n", verbWidth, "", p.Paint(Dim, p.Commands(Clean(h))))
	}
}

// Done writes the end of a command that did several steps.
func (p *Printer) Done(text string) {
	marker := "Done:"
	if p.color {
		marker = p.Paint(Green, "✓")
	}
	_, _ = fmt.Fprintf(p.w, "%s %s\n", marker, p.Commands(text))
}

// Line writes a plain line, with its commands painted.
func (p *Printer) Line(text string) { _, _ = fmt.Fprintln(p.w, p.Commands(text)) }

// Note writes a dimmed line, with its commands painted.
func (p *Printer) Note(text string) { _, _ = fmt.Fprintln(p.w, p.Paint(Dim, p.Commands(text))) }

// Heading writes the title of a part of a longer command, such as setup.
func (p *Printer) Heading(title string) {
	if p.color {
		_, _ = fmt.Fprintf(p.w, "\n%s\n", p.Paint(Bold, title))
		return
	}
	_, _ = fmt.Fprintf(p.w, "\n== %s\n", title)
}

// HelpError is an error with what the user can do about it.
type HelpError struct {
	Err  error
	Help string
}

// Error returns the error's message alone.
func (e HelpError) Error() string { return e.Err.Error() }

// Unwrap returns the error.
func (e HelpError) Unwrap() error { return e.Err }

// WithHelp adds what to do to an error; help may name commands in backticks.
func WithHelp(err error, help string) error { return HelpError{Err: err, Help: help} }

// Error writes an error: "error: <message>", the lines after its first
// indented, then "help: <what to do>" when it has one.
func (p *Printer) Error(err error) {
	lines := strings.Split(Clean(err.Error()), "\n")
	_, _ = fmt.Fprintf(p.w, "%s %s\n", p.Paint(Red, "error:"), p.Commands(lines[0]))
	for _, line := range lines[1:] {
		_, _ = fmt.Fprintf(p.w, "       %s\n", p.Commands(strings.TrimPrefix(line, "  ")))
	}
	var help HelpError
	if errors.As(err, &help) && help.Help != "" {
		helpLines := strings.Split(Clean(help.Help), "\n")
		_, _ = fmt.Fprintf(p.w, " %s %s\n", p.Paint(Cyan, "help:"), p.Commands(helpLines[0]))
		for _, line := range helpLines[1:] {
			_, _ = fmt.Fprintf(p.w, "       %s\n", p.Commands(line))
		}
	}
}
