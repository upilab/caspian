//go:build linux

// Tests for caspian-guest's command line.
//
// These tests need no VM. They check that its help and errors are the host CLI's: the help's
// layout, a wrong command line and an unknown tool as usage errors that say where the help is, and
// the version.
package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestCommandLine(t *testing.T) {
	for _, tc := range []struct {
		args                 []string
		code                 int
		stdout, absent, help string
	}{
		{[]string{"--help"}, 0, "Usage: caspian-guest [options] <command>\n\nCommands:\n  tools", "motd", ""},
		{[]string{"-v", "--help"}, 0, "Used behind the scenes:\n  motd", "", ""},
		{[]string{"tools", "install", "--help"}, 0, "Run `caspian-guest tools list` to see the available tools.", "", ""},
		{[]string{"tools", "list"}, 0, "agy              Google's Antigravity CLI", "", ""},
		{[]string{"--version"}, 0, "caspian-guest dev\n", "", ""},
		{nil, 2, "", "", "help: run `caspian-guest --help` to see its commands"},
		{[]string{"tools"}, 2, "", "", "help: run `caspian-guest tools --help` to see its commands"},
		{[]string{"tools", "install", "unknown"}, 2, "", "",
			"error: caspian-guest has no tool unknown; run `caspian-guest tools list` to see them"},
		{[]string{"tools", "edit"}, 2, "", "", "help: run `caspian-guest tools edit --help` to see how to use it"},
	} {
		var stdout, stderr bytes.Buffer
		code := run(tc.args, &stdout, &stderr)
		if code != tc.code || !strings.Contains(stdout.String(), tc.stdout) ||
			(tc.absent != "" && strings.Contains(stdout.String(), tc.absent)) ||
			!strings.Contains(stderr.String(), tc.help) {
			t.Errorf("%v: exit %d\nstdout:\n%s\nstderr:\n%s", tc.args, code, stdout.String(), stderr.String())
		}
	}
}
