// Tests for the output style, plain (as piped) and with colors.
//
// These tests need no VM. They check steps, warnings and errors with their help lines, the
// colors on a terminal, tables aligned by visible width, and that [Clean] keeps control
// sequences out.
package ui

import (
	"bytes"
	"errors"
	"testing"
)

func TestPlainOutput(t *testing.T) {
	var out bytes.Buffer
	p := New(&out) // not a terminal: no colors
	p.Step("Started", "organization1.project1.main", "ssh `project1.main.caspian`")
	p.Doing("Building", "organization1/project1:3", "")
	p.Warn("the image is behind", "run `caspian recreate main`")
	p.Done("in 31 s")
	want := "     Started  organization1.project1.main  ssh project1.main.caspian\n" +
		"    Building  organization1/project1:3\n" +
		"    warning:  the image is behind\n" +
		"              run `caspian recreate main`\n" +
		"Done: in 31 s\n"
	if out.String() != want {
		t.Errorf("got\n%s\nwant\n%s", out.String(), want)
	}
}

func TestErrorWithHelp(t *testing.T) {
	var out bytes.Buffer
	err := WithHelp(errors.New("image personal/pj1:1 already exists"),
		"bump the version in caspian.yaml, or build this one again:\n`caspian image build --force`")
	New(&out).Error(err)
	want := "error: image personal/pj1:1 already exists\n" +
		" help: bump the version in caspian.yaml, or build this one again:\n" +
		"       `caspian image build --force`\n"
	if out.String() != want {
		t.Errorf("got\n%s\nwant\n%s", out.String(), want)
	}
	out.Reset()
	New(&out).Error(errors.New("main means several instances; say which one:\n" +
		"  organization1.project1.main\n  organization1.project2.main"))
	want = "error: main means several instances; say which one:\n" +
		"       organization1.project1.main\n       organization1.project2.main\n"
	if out.String() != want {
		t.Errorf("a list in an error: got\n%s", out.String())
	}
}

func TestColours(t *testing.T) {
	var out bytes.Buffer
	p := &Printer{w: &out, color: true}
	if got := p.Commands("run `caspian status` now"); got != "run \x1b[36mcaspian status\x1b[0m now" {
		t.Errorf("commands: %q", got)
	}
	if got := p.Commands("an `unpaired backtick"); got != "an `unpaired backtick" {
		t.Errorf("an unpaired backtick: %q", got)
	}
	p.Step("Built", "organization1/project1:3", "24 s")
	if want := "\x1b[1;32m       Built\x1b[0m  organization1/project1:3  \x1b[2m24 s\x1b[0m\n"; out.String() != want {
		t.Errorf("step: %q", out.String())
	}
}

func TestBar(t *testing.T) {
	plain := &Printer{}
	for percent, want := range map[int]string{
		0: "╌╌╌╌╌╌╌╌", 5: "╌╌╌╌╌╌╌╌", 23: "━━╌╌╌╌╌╌", 50: "━━━━╌╌╌╌", 100: "━━━━━━━━", 140: "━━━━━━━━", -1: "········",
	} {
		if got := plain.Bar(percent, 8); got != want {
			t.Errorf("a bar of %d %%: %q, want %q", percent, got, want)
		}
	}
	colored := &Printer{color: true}
	for percent, want := range map[int]string{
		69: "\x1b[1;32m━━━━━━\x1b[0m\x1b[2m╌╌\x1b[0m", // green
		70: "\x1b[1;33m━━━━━━\x1b[0m\x1b[2m╌╌\x1b[0m", // yellow
		90: "\x1b[1;31m━━━━━━━\x1b[0m\x1b[2m╌\x1b[0m", // red
	} {
		if got := colored.Bar(percent, 8); got != want {
			t.Errorf("a colored bar of %d %%: %q, want %q", percent, got, want)
		}
	}
}

func TestTableAlignsByVisibleWidth(t *testing.T) {
	var plain, colored bytes.Buffer
	table := Table{Header: []string{"INSTANCE", "STATE", "CPU"}, Right: map[int]bool{2: true}}
	table.Add(Cell{Text: "organization1.project1.main"}, Cell{Text: "● running", Style: Green}, Cell{Text: "2"})
	table.Add(Cell{Text: "x"}, Cell{Text: "○ stopped", Style: Dim}, Cell{Text: "12"})
	New(&plain).Write(table)
	want := "INSTANCE                     STATE      CPU\n" +
		"organization1.project1.main  ● running    2\n" +
		"x                            ○ stopped   12\n"
	if plain.String() != want {
		t.Errorf("got\n%s\nwant\n%s", plain.String(), want)
	}
	(&Printer{w: &colored, color: true}).Write(table)
	if !bytes.Contains(colored.Bytes(), []byte("\x1b[1;32m● running\x1b[0m    2")) {
		t.Errorf("colored cells keep the columns:\n%q", colored.String())
	}
}

func TestClean(t *testing.T) {
	if got := Clean("evil\x1b]0;title\x07name\u009b\n\tok"); got != "evil?]0;title?name?\n\tok" {
		t.Errorf("Clean = %q, want the control characters replaced and line breaks and tabs kept", got)
	}
}

func TestCleanKeepsControlSequencesOut(t *testing.T) {
	var out bytes.Buffer
	p := &Printer{w: &out, color: true}
	table := Table{Header: []string{"COMMAND"}}
	table.Add(Cell{Text: "sh -c \x1b]52;c;cm0gLXJmIH4=\x07\x9b2J"})
	p.Write(table)
	New(&out).Error(errors.New("bad value \x1b]0;title\x07 in org.yaml"))
	New(&out).Warn("text \x1b[2J", "help \x1b[2J")
	for _, c := range []string{"\x1b]", "\x07", "\x9b", "\x1b[2J"} {
		if bytes.Contains(out.Bytes(), []byte(c)) {
			t.Errorf("%q reached the terminal: %q", c, out.String())
		}
	}
	if got := Clean("tab\tand\nline é"); got != "tab\tand\nline é" {
		t.Errorf("printable text is kept: %q", got)
	}
}
