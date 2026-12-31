// Tests for the developer's own files that Caspian changes: the completion files follow the
// XDG variables when they are absolute paths, and their defaults stay where they were.

package state

import (
	"path/filepath"
	"testing"
)

func TestCompletionFiles(t *testing.T) {
	h := Home{User: "/home/dev", Dir: "/home/dev/.caspian"}
	t.Setenv("XDG_DATA_HOME", "/data")
	t.Setenv("XDG_CONFIG_HOME", "relative") // not absolute: the default applies
	for shell, want := range map[string]string{
		"bash": "/data/bash-completion/completions/caspian",
		"zsh":  "/data/zsh/site-functions/_caspian",
		"fish": "/home/dev/.config/fish/completions/caspian.fish",
	} {
		if got := h.CompletionFiles()[shell]; got != filepath.FromSlash(want) {
			t.Errorf("%s: got %s, want %s", shell, got, want)
		}
	}
	want := filepath.FromSlash("/home/dev/.local/share/bash-completion/completions/caspian")
	if got := h.DefaultCompletionFiles()["bash"]; got != want {
		t.Errorf("default bash: got %s, want %s", got, want)
	}
}

func TestUserFiles(t *testing.T) {
	h := Home{User: "/home/dev", Dir: "/home/dev/.caspian"}
	for got, want := range map[string]string{
		h.InstalledBinary(): "/home/dev/.local/bin/caspian",
		h.Bashrc():          "/home/dev/.bashrc",
		h.Zshrc():           "/home/dev/.zshrc",
		h.UserSSHConfig():   "/home/dev/.ssh/config",
		h.Mount("org1", "project1", "main", "src"): "/home/dev/.caspian/mounts/org1/project1/main/src",
	} {
		if got != filepath.FromSlash(want) {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}
