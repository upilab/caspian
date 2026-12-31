//go:build linux

// System test of `caspian shell`, `status <name>` and `logs` on the example project.
//
// These tests need KVM and run on the test machine. They check a command's exit code, output and
// input without a terminal, and a login shell on a terminal (from `script`), in /work.
package test

import (
	"bytes"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// shell runs `caspian shell` without a terminal and returns its standard
// output, standard error and exit code.
func (e env) shell(t *testing.T, repo, stdin string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(e.caspian, append([]string{"-C", repo, "shell"}, args...)...)
	cmd.Env = e.environ()
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return stdout.String(), stderr.String(), code
}

// onTerminal runs `caspian shell` on a pseudo-terminal from `script`,
// typing each line of keys after a pause, and returns what the terminal
// showed.
func (e env) onTerminal(t *testing.T, repo string, keys []string, args ...string) string {
	t.Helper()
	return e.terminal(t, repo, keys, append([]string{"shell"}, args...)...)
}

// terminal runs a caspian command on a pseudo-terminal, typing each line of
// keys after a pause, and returns what the terminal showed.
func (e env) terminal(t *testing.T, repo string, keys []string, args ...string) string {
	t.Helper()
	var typing strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&typing, "sleep 2; printf '%%s\\r' %s; ", shellQuote(k))
	}
	command := e.caspian + " -C " + shellQuote(repo) + " " + strings.Join(args, " ")
	script := "(" + typing.String() + "sleep 2) | script -qec " + shellQuote(command) + " /dev/null"
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = e.environ()
	out, _ := cmd.CombinedOutput()
	return string(out)
}

// shellQuote quotes a string for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func TestShellAndObservability(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}

	// Commands without a terminal: output streams, input and exit codes.
	stdout, stderr, code := e.shell(t, repo, "", "main", "--", "sh", "-c", "echo out; echo err >&2; exit 3")
	if stdout != "out\n" || stderr != "err\n" || code != 3 {
		t.Errorf("got %q, %q, exit %d", stdout, stderr, code)
	}
	if stdout, _, code := e.shell(t, repo, "from the host\n", "main", "--", "cat"); stdout != "from the host\n" ||
		code != 0 {
		t.Errorf("cat got %q, exit %d", stdout, code)
	}
	// A terminal the image does not describe, such as kitty's, falls back to
	// one it does, so full-screen programs start.
	kitty := exec.Command(e.caspian, "-C", repo, "shell", "main", "--", "sh", "-c", "echo $TERM")
	kitty.Env = append(e.environ(), "TERM=xterm-kitty")
	if out, err := kitty.Output(); err != nil || strings.TrimSpace(string(out)) != "xterm-256color" {
		t.Errorf("TERM=xterm-kitty becomes %q in the VM (%v)", strings.TrimSpace(string(out)), err)
	}
	stdout, _, _ = e.shell(t, repo, "", "main", "--", "sh", "-c", "whoami; pwd; echo $HOME")
	if stdout != "dev\n/work\n/home/dev\n" {
		t.Errorf("commands run as dev in /work, with its home in /home/dev: %q", stdout)
	}
	if _, stderr, code := e.shell(t, repo, "", "main"); code == 0 || !strings.Contains(stderr, "needs a terminal") {
		t.Errorf("a session without a terminal is refused: %q", stderr)
	}

	// A login shell on a terminal, in /work, which ends with exit. The
	// arithmetic tells the output from the typed line.
	screen := e.onTerminal(t, repo, []string{"echo inside-$((6*7)) $PWD", "shopt -q login_shell && echo login-$((2*3))",
		"exit"}, "main")
	if !strings.Contains(screen, "inside-42 /work") || !strings.Contains(screen, "login-6") {
		t.Errorf("a login shell in /work ran the typed commands:\n%.500s", screen)
	}
	if stdout, _, _ := e.shell(t, repo, "", "main", "--", "tty"); !strings.Contains(stdout, "not a tty") {
		t.Errorf("a command from a script gets no terminal: %q", stdout)
	}
	if screen := e.onTerminal(t, repo, nil, "main", "--", "tty"); !strings.Contains(screen, "/dev/pts/") {
		t.Errorf("a command on a terminal gets one:\n%s", screen)
	}

	card, _ := e.run(t, "-C", repo, "status", "main")
	if !strings.Contains(card, "sshd") {
		t.Error("status main lists the processes")
	}
	// What the instance uses: its load, its memory, its disks as the guest sees them, its network.
	const size = `[\d.]+ (MB|GB)`
	for _, want := range []string{`load +[━╌]{8}  \d+% in the last minute, \d+% in 5, \d+% in 15`,
		`memory +[━╌]{8}  ` + size + ` occupied of `, `work \+ home [━╌]{8}  ` + size + ` of `,
		`system +[━╌]{8}  ` + size + ` of `, `network +` + size + ` sent · ` + size + ` received`} {
		if !regexp.MustCompile(want).MatchString(card) {
			t.Errorf("status main lacks %q:\n%s", want, card)
		}
	}
	// The table for scripts has the load and the occupied memory in columns of their own.
	if out, _ := e.run(t, "-C", repo, "status"); !regexp.MustCompile(
		`organization1\.project1\.main +running +\S+ +\d+ +.* GB +(yes|no) +\S+ +\d+% +` + size).MatchString(out) {
		t.Errorf("the table of status lacks the load and the occupied memory:\n%s", out)
	}
	if out, ok := e.run(t, "-C", repo, "stats"); ok || !strings.Contains(out, "unknown command") {
		t.Errorf("caspian stats is gone: %s", out)
	}
	if out, _ := e.run(t, "-C", repo, "logs", "main"); !strings.Contains(out, "caspian-init: sshd started") {
		t.Error("logs show the guest's console")
	}
}
