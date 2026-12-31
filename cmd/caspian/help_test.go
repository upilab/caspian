// Tests for the layout of `caspian --help`.
//
// These tests need no VM. They check that every visible command belongs to a group, that -v adds
// the commands and flags used behind the scenes, that piped help is plain, that a usage error says
// where the help is, and that a mistyped subcommand is a usage error.
package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestHelpGroupsEveryCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("--help: %s", stderr.String())
	}
	help := stdout.String()
	if strings.Contains(help, "Additional Commands") {
		t.Errorf("a visible command is in no group:\n%s", help)
	}
	last := -1
	for _, group := range commandGroups {
		at := strings.Index(help, group.title)
		if at < last {
			t.Errorf("%q is missing or out of order:\n%s", group.title, help)
		}
		last = at
	}
	if start, stop := strings.Index(help, "\n  start "), strings.Index(help, "\n  stop "); start < 0 || stop < start {
		t.Errorf("commands keep the groups' order, start before stop:\n%s", help)
	}
}

func TestVerboseHelpShowsWhatRunsBehindTheScenes(t *testing.T) {
	help := func(args ...string) string {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 0 {
			t.Fatalf("%v: %s", args, stderr.String())
		}
		return stdout.String()
	}
	plain, verbose := help("--help"), help("-v", "--help")
	for _, name := range []string{"ssh-proxy", "ssh-known-hosts", "internal-host", "completion"} {
		if strings.Contains(plain, "\n  "+name+" ") {
			t.Errorf("--help shows %s:\n%s", name, plain)
		}
		if at := strings.Index(verbose, "\n  "+name+" "); at < strings.Index(verbose, behindTheScenes.title) {
			t.Errorf("-v --help lists %s under %q:\n%s", name, behindTheScenes.title, verbose)
		}
	}
	if strings.Index(verbose, behindTheScenes.title) < strings.Index(verbose, "Caspian itself:") {
		t.Errorf("the group comes last:\n%s", verbose)
	}
	// A hidden flag, which self-update passes to cleanup.
	if strings.Contains(help("cleanup", "--help"), "--after-update") ||
		!strings.Contains(help("cleanup", "-v", "--help"), "--after-update") {
		t.Error("cleanup's --after-update shows with -v only")
	}
}

func TestUsageErrorSaysWhereTheHelpIs(t *testing.T) {
	for _, tc := range []struct {
		args []string
		help string
	}{
		{[]string{"image", "ls", "extra"}, "help: run `caspian image ls --help` to see how to use it"},
		{[]string{"image", "biuld"}, "help: run `caspian image --help` to see its commands"},
		{[]string{"logs", "--frob"}, "help: run `caspian logs --help` to see how to use it"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(tc.args, &stdout, &stderr); code != 2 {
			t.Errorf("%v: exit %d", tc.args, code)
		}
		if got := stderr.String(); !strings.Contains(got, tc.help) || strings.Contains(got, "Usage:") {
			t.Errorf("%v: stderr:\n%s", tc.args, got)
		}
	}
}

func TestMistypedSubcommandIsAUsageError(t *testing.T) {
	for _, args := range [][]string{{"image", "biuld"}, {"org", "rmm", "organization1"}, {"image"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 2 {
			t.Errorf("%v: exit %d, want 2\n%s", args, code, stderr.String())
		}
	}
}

func TestPipedHelpIsPlain(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"logs", "--help"}, &stdout, &stderr); code != 0 {
		t.Fatal(stderr.String())
	}
	help := stdout.String()
	for _, want := range []string{"Usage: caspian logs [options] [name]", "\nOptions:\n", "\nGlobal options:\n",
		"-n, --lines <lines>  Show the last lines of each log (default 40)", "-h, --help"} {
		if !strings.Contains(help, want) {
			t.Errorf("logs --help lacks %q:\n%s", want, help)
		}
	}
	if strings.Contains(help, "\x1b[") {
		t.Errorf("piped help has colors:\n%q", help)
	}
}
