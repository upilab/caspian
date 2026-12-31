// Tests for shell completion.
//
// These tests need no VM. They check the scripts, the names the commands complete, their
// installation, and that a zsh block written with other XDG folders is still found.
package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/state"
)

func TestCompletionScripts(t *testing.T) {
	for shell, want := range map[string]string{
		"bash": "__start_caspian", "zsh": "#compdef caspian", "fish": "complete -c caspian",
	} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"completion", shell}, &stdout, &stderr); code != 0 ||
			!strings.Contains(stdout.String(), want) {
			t.Errorf("completion %s: exit %d, lacks %q: %s", shell, code, want, stderr.String())
		}
	}
}

// complete returns what the shell would offer after the words.
func complete(t *testing.T, words ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	run(append([]string{"__complete"}, words...), &stdout, &stderr)
	return stdout.String()
}

func TestNameCompletion(t *testing.T) {
	_, elsewhere := instancesOnMachine(t)
	if err := os.Chdir(elsewhere); err != nil {
		t.Fatal(err)
	}
	start := complete(t, "start", "")
	for _, want := range []string{
		"instance1\tstopped · organization1/project1:1\n",                   // a unique name is enough
		"project1.main\tstopped · organization1/project1:1\n",               // main is in two projects
		"organization1.project1.main\tstopped · organization1/project1:1\n", // and the full name
		"project2.main\tstopped · organization1/project2:1\n",
	} {
		if !strings.Contains(start, want) {
			t.Errorf("start lacks %q:\n%s", want, start)
		}
	}
	if strings.HasPrefix(start, "main\t") || strings.Contains(start, "\nmain\t") {
		t.Errorf("a bare main means two instances:\n%s", start)
	}
	if got := complete(t, "start", "instance1", ""); strings.Contains(got, "instance1") {
		t.Errorf("one name only:\n%s", got)
	}
	status := complete(t, "status", "")
	for _, want := range []string{"organization1\torg\n", "project1\tproject\n", "project2\tproject\n", "instance1\t"} {
		if !strings.Contains(status, want) {
			t.Errorf("status lacks %q:\n%s", want, status)
		}
	}
	if got := complete(t, "image", "build", ""); !strings.Contains(got, "project1\tproject\n") {
		t.Errorf("image build completes projects:\n%s", got)
	}
	if got := complete(t, "create", ""); !strings.Contains(got, "project1.\n") || !strings.Contains(got, "project2.\n") {
		t.Errorf("create completes <project>.:\n%s", got)
	}
	if got := complete(t, "fs", "ls", ""); !strings.Contains(got, "instance1:\t") || !strings.Contains(got, ":6\n") {
		t.Errorf("fs completes <instance>: without a space after it:\n%s", got)
	}
}

func TestInstallCompletion(t *testing.T) {
	user := t.TempDir()
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("SHELL", "/usr/bin/zsh")
	home := state.Home{User: user, Dir: filepath.Join(user, ".caspian")}
	root := newRoot(&bytes.Buffer{}, &bytes.Buffer{})
	if err := installCompletion(root, home); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".local/share/bash-completion/completions/caspian",
		".local/share/zsh/site-functions/_caspian", ".config/fish/completions/caspian.fish"} {
		if info, err := os.Stat(filepath.Join(user, path)); err != nil || info.Size() == 0 {
			t.Errorf("%s: %v", path, err)
		}
	}
	zshrc, _ := os.ReadFile(filepath.Join(user, ".zshrc"))
	if !strings.Contains(string(zshrc), "fpath=("+filepath.Join(user, ".local/share/zsh/site-functions")+" $fpath)") {
		t.Errorf("~/.zshrc:\n%s", zshrc)
	}
	if err := installCompletion(root, home); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(filepath.Join(user, ".zshrc")); !bytes.Equal(again, zshrc) {
		t.Error("installing twice adds the zsh lines once")
	}
	if err := removeCompletion(home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(user, ".config/fish/completions/caspian.fish")); !os.IsNotExist(err) {
		t.Error("removed")
	}
	if after, _ := os.ReadFile(filepath.Join(user, ".zshrc")); strings.Contains(string(after), "caspian") {
		t.Errorf("the zsh lines are removed:\n%s", after)
	}
}

func TestZshBlockFromOtherFolders(t *testing.T) {
	user := t.TempDir()
	t.Setenv("SHELL", "/usr/bin/zsh")
	home := state.Home{User: user, Dir: filepath.Join(user, ".caspian")}
	root := newRoot(&bytes.Buffer{}, &bytes.Buffer{})
	writeFile(t, filepath.Join(user, ".zshrc"), "export EDITOR=vi\n")
	t.Setenv("XDG_DATA_HOME", filepath.Join(user, "data"))
	if err := installCompletion(root, home); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", "")
	if err := installCompletion(root, home); err != nil { // from a shell without XDG_DATA_HOME
		t.Fatal(err)
	}
	zshrc, _ := os.ReadFile(filepath.Join(user, ".zshrc"))
	if strings.Count(string(zshrc), zshBlockStart) != 1 {
		t.Errorf("one block, whatever the folders:\n%s", zshrc)
	}
	if err := removeCompletion(home); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(filepath.Join(user, ".zshrc")); string(after) != "export EDITOR=vi\n" {
		t.Errorf("removed, the rest kept: %q", after)
	}
}
