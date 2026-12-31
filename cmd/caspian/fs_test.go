// Tests for the paths of `caspian fs`.
//
// These tests need no instance. They check which arguments are read as <name>:<path>.
package main

import "testing"

func TestRemotePattern(t *testing.T) {
	for arg, want := range map[string]bool{
		"main:/work": true, "main:": true, "organization1.project1.main:/work/x": true, "project1.main:/x": true,
		":/work": true, "second-2:notes.txt": true, "./a:b": false, "/tmp/x:y": false, "file.txt": false,
		"Main:/work": false, "a/b:/x": false, "organization1/project1/main:/x": false, "a.b.c.d:/x": false, "a..b:/x": false,
	} {
		if got := remotePattern.MatchString(arg); got != want {
			t.Errorf("%q: %v, want %v", arg, got, want)
		}
	}
}
