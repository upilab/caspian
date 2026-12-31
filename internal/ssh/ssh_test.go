// Tests for Caspian's SSH files and names.
//
// These tests need no VM. They check adding and removing the Include line, also through a
// linked ~/.ssh/config, the configuration Caspian writes, and which host keys are valid.
package ssh

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/state"
)

// testHome returns a Caspian home in a temporary folder.
func testHome(t *testing.T) state.Home {
	t.Helper()
	user := t.TempDir()
	return state.Home{User: user, Dir: filepath.Join(user, ".caspian")}
}

func TestInclude(t *testing.T) {
	home := testHome(t)
	if HasInclude(home) {
		t.Error("no ~/.ssh/config, no Include")
	}
	path := filepath.Join(home.User, ".ssh", "config")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("Host work\n    User me\n"+IncludeLine+"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if HasInclude(home) {
		t.Error("an Include after a Host block applies to that block only")
	}
	if err := AddInclude(home); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	kept := "Host work\n    User me\n" + IncludeLine + "\n"
	if !strings.HasPrefix(string(data), "# Added by Caspian") || !strings.HasSuffix(string(data), kept) ||
		!HasInclude(home) {
		t.Errorf("~/.ssh/config:\n%s", data)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o640 {
		t.Errorf("the file's mode is kept: %v", info.Mode())
	}
	changed, err := RemoveInclude(home)
	data, _ = os.ReadFile(path)
	if err != nil || !changed || string(data) != "Host work\n    User me\n"+IncludeLine+"\n" {
		t.Errorf("RemoveInclude restores the file: %v %v\n%s", changed, err, data)
	}
	if err := AddInclude(home); err != nil {
		t.Fatal(err)
	}
	if IncludeDeclined(home) {
		t.Error("not declined yet")
	}
	if err := DeclineInclude(home); err != nil || !IncludeDeclined(home) {
		t.Errorf("declined: %v", err)
	}
}

func TestWriteConfig(t *testing.T) {
	home := testHome(t)
	if err := WriteConfig(home, "/opt/my tools/caspian"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(ConfigFile(home))
	for _, want := range []string{"Host *.caspian\n", `ProxyCommand "/opt/my tools/caspian" ssh-proxy %h`,
		"IdentityFile " + home.SSHKey(), "UserKnownHostsFile /dev/null",
		`KnownHostsCommand "/opt/my tools/caspian" ssh-known-hosts %H`, "StrictHostKeyChecking yes",
		"ForwardAgent no"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("config lacks %q:\n%s", want, data)
		}
	}
}

func TestValidHostKey(t *testing.T) {
	for key, want := range map[string]bool{
		"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIH8":                              true,
		"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIH8 root@project1-main":           true,
		"ssh-ed25519 AAAAC3Nz\n@cert-authority *.caspian ssh-ed25519 AAAAC3Nz": false,
		"ssh-ed25519 AAAAC3Nz\r\n* ssh-ed25519 AAAA":                           false,
		"@revoked * ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIH8":                   false,
		"": false,
	} {
		if got := ValidHostKey(key); got != want {
			t.Errorf("%q: %v, want %v", key, got, want)
		}
	}
	if got := KnownHostsLine("project1.caspian", "ssh-ed25519 AAAA root@project1-main\n"); got !=
		"project1.caspian ssh-ed25519 AAAA root@project1-main" {
		t.Errorf("known_hosts line %q", got)
	}
}

func TestIncludeKeepsALinkedConfig(t *testing.T) {
	home := testHome(t)
	dotfiles := filepath.Join(home.User, "dotfiles", "ssh_config")
	if err := os.MkdirAll(filepath.Dir(dotfiles), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dotfiles, []byte("Host work\n    User me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home.User, ".ssh", "config")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dotfiles, link); err != nil {
		t.Fatal(err)
	}
	if err := AddInclude(home); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Error("~/.ssh/config is still a link")
	}
	if data, _ := os.ReadFile(dotfiles); !strings.Contains(string(data), IncludeLine) {
		t.Errorf("the dotfiles copy has the Include line:\n%s", data)
	}
	if _, err := RemoveInclude(home); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Lstat(link); info.Mode()&os.ModeSymlink == 0 {
		t.Error("removing keeps the link too")
	}
}
