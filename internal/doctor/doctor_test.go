// Tests for the checks that need no KVM: the components and the SSH Include line.
//
// These tests need no VM. They check where the Include line must sit in ~/.ssh/config, and that
// a missing component warns while a wrong checksum fails.
package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/selfupdate"
	"caspian/internal/state"
)

func TestSSHInclude(t *testing.T) {
	for _, tc := range []struct {
		config string
		want   Level
	}{
		{"Include ~/.caspian/ssh/config\nHost x\n", OK},
		{"# my hosts\n\ninclude ~/.caspian/ssh/config\n", OK},
		{"Host x\n  Include ~/.caspian/ssh/config\n", Warning}, // after a Host block it applies to that block only
		{"Host x\n", Warning},
	} {
		user := t.TempDir()
		home := state.Home{User: user, Dir: filepath.Join(user, ".caspian")}
		if err := os.MkdirAll(filepath.Join(user, ".ssh"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(user, ".ssh", "config"), []byte(tc.config), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := checkSSHInclude(home); got.Level != tc.want {
			t.Errorf("%q: %v, want %v", tc.config, got, tc.want)
		}
	}
}

func TestComponents(t *testing.T) {
	user := t.TempDir()
	home := state.Home{User: user, Dir: filepath.Join(user, ".caspian")}
	if got := checkComponents(home, selfupdate.Manifest{}); got[0].Level != Warning {
		t.Errorf("a development build warns: %v", got)
	}
	m := selfupdate.Manifest{Version: "1", Components: []selfupdate.Component{
		{Name: "kernel", Version: "1", File: "vmlinux", SHA256: strings.Repeat("0", 64)},
	}}
	if got := checkComponents(home, m); got[0].Level != Warning || !strings.Contains(got[0].Detail, "`caspian setup`") {
		t.Errorf("a missing component warns: %v", got)
	}
	path := selfupdate.Path(home, m.Components[0])
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := checkComponents(home, m); got[0].Level != Failure {
		t.Errorf("a modified component fails: %v", got)
	}
	if Print(&strings.Builder{}, checkComponents(home, m)) {
		t.Error("a failure makes doctor fail")
	}
}
