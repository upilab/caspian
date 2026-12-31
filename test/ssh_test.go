//go:build linux

// System test of SSH by name.
//
// These tests need KVM and run on the test machine. They check that the first `caspian start` offers
// the Include line once, that `ssh project1.main.caspian` then connects through
// `caspian ssh-proxy` with host-key checking on and no prompt, across recreate, that a stopped
// instance is named, and that rm forgets the host key.
package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// sshCommand is OpenSSH running a command in an instance, by its SSH name,
// through Caspian's SSH configuration, with any further ssh options. ssh reads
// ~ from the password database, not from $HOME, so the test names the file
// instead of using ~/.ssh/config.
func (e env) sshCommand(host, command string, options ...string) *exec.Cmd {
	args := append([]string{"-F", filepath.Join(e.home, ".caspian", "ssh", "config"), "-o", "BatchMode=yes"},
		options...)
	cmd := exec.Command("ssh", append(args, host, command)...)
	cmd.Env = e.environ()
	return cmd
}

// ssh runs a command in an instance with OpenSSH, by its SSH name, as a user
// would, and returns its output, its error output and whether it succeeded.
func (e env) ssh(t *testing.T, host, command string) (string, string, bool) {
	t.Helper()
	cmd := e.sshCommand(host, command)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return strings.TrimSpace(stdout.String()), stderr.String(), err == nil
}

func TestSSHByName(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)

	// On a terminal, the first create offers the Include line.
	// On a terminal the output has colors: the checks read the text.
	out := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(e.terminal(t, repo, []string{"y"}, "create", "main"), "")
	t.Logf("create main on a terminal:\n%s", out)
	if !strings.Contains(out, "Add it? [y/N]") || !strings.Contains(out, "Added  the Include line  to ~/.ssh/config") ||
		!strings.Contains(out, "ssh project1.main.caspian") {
		t.Fatal("the first create offers the Include line and prints the SSH name")
	}
	if _, ok := e.timed(t, "-C", repo, "start", "main"); !ok {
		t.Fatal("start main")
	}
	config, _ := os.ReadFile(filepath.Join(e.home, ".ssh", "config"))
	if !strings.Contains(string(config), "\nInclude ~/.caspian/ssh/config\n") {
		t.Errorf("~/.ssh/config:\n%s", config)
	}
	if out, _ := e.run(t, "-C", repo, "doctor"); !strings.Contains(out, "includes Caspian's SSH configuration") {
		t.Error("doctor finds the Include line")
	}
	declareInstance(t, repo, "instance1", "")
	out, ok := e.created(t, "-C", repo, "create", "instance1")
	if !ok || strings.Contains(out, "Add it?") || !strings.Contains(out, "ssh project1.instance1.caspian") {
		t.Error("the next create does not ask again")
	}

	// ssh by both names, with strict host-key checking and no prompt.
	if got, stderr, ok := e.ssh(t, "project1.main.caspian", "hostname; whoami"); !ok || got != "project1-main\ndev" {
		t.Errorf("ssh project1.main.caspian: %q %s", got, stderr)
	}
	// An interactive login starts in /work; a command sent over SSH, in the
	// home.
	if got, stderr, ok := e.ssh(t, "project1.main.caspian", "pwd; bash -lic pwd 2>/dev/null"); !ok ||
		got != "/home/dev\n/work" {
		t.Errorf("a command starts in the home, a login in /work: %q %s", got, stderr)
	}
	if got, stderr, ok := e.ssh(t, "organization1.project1.instance1.caspian", "hostname"); !ok ||
		got != "project1-instance1" {
		t.Errorf("ssh organization1.project1.instance1.caspian: %q %s", got, stderr)
	}
	// What VS Code Remote-SSH does first over that connection: download its
	// server, from the hosts of the entry vscode of defaults.yaml.
	got, stderr, ok := e.ssh(t, "project1.main.caspian", "curl -sSfL -o /tmp/vscode-server.tar.gz -w '%{http_code} "+
		"%{size_download}' https://update.code.visualstudio.com/latest/server-linux-x64/stable")
	t.Logf("VS Code server download: %s %s", got, stderr)
	if !ok || !strings.HasPrefix(got, "200 ") {
		t.Error("the VS Code server downloads through the entry vscode")
	}
	if _, ok := e.timed(t, "-C", repo, "recreate", "main", "--force"); !ok {
		t.Fatal("recreate main")
	}
	if got, stderr, ok := e.ssh(t, "project1.main.caspian", "hostname"); !ok || got != "project1-main" {
		t.Errorf("after recreate, the host key is the same: %q %s", got, stderr)
	}

	// ssh starts a stopped instance, and says so on standard error; delete forgets its host key.
	if _, ok := e.run(t, "-C", repo, "stop", "instance1"); !ok {
		t.Fatal("stop instance1")
	}
	if got, stderr, ok := e.ssh(t, "project1.instance1.caspian", "hostname"); !ok || got != "project1-instance1" ||
		!strings.Contains(stderr, "Started") {
		t.Errorf("ssh to a stopped instance starts it: %q %s", got, stderr)
	}
	if _, ok := e.run(t, "-C", repo, "rm", "instance1", "--force"); !ok {
		t.Fatal("delete instance1")
	}
	// ssh learns host keys from Caspian, under whichever name means the
	// instance; a deleted instance has none.
	for _, host := range []string{"project1.main.caspian", "organization1.project1.main.caspian", "main.caspian"} {
		if out, _ := e.run(t, "ssh-known-hosts", host); !strings.HasPrefix(out, host+" ssh-ed25519 ") ||
			strings.Count(out, "\n") != 1 {
			t.Errorf("ssh-known-hosts %s: %q", host, out)
		}
	}
	if out, _ := e.run(t, "ssh-known-hosts", "project1.instance1.caspian"); out != "" {
		t.Errorf("a deleted instance has no host key: %q", out)
	}
	if _, err := os.Stat(filepath.Join(e.home, ".caspian", "ssh", "known_hosts")); !os.IsNotExist(err) {
		t.Error("no known_hosts file is written")
	}
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Error("stop main")
	}
}
