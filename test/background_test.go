//go:build linux

// System tests of the background and the connections.
//
// These tests need KVM and run on the test machine. They check that `create` starts nothing, that
// a connection starts a stopped instance, which stops when its last connection closes, that
// `start` keeps an instance in the background, what `stop`, `stop --now` and `restart` do with
// connections open, and that the memory of an instance that stopped goes back to the others.
package test

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// instanceLine returns an instance's line of `caspian status`, as a pipe gets it: its state,
// then, for a running instance, whether it is in the background and its connections.
func (e env) instanceLine(t *testing.T, name string) (state, background, connections string) {
	t.Helper()
	cmd := exec.Command(e.caspian, "status")
	cmd.Env = e.environ()
	out, _ := cmd.Output()
	line := regexp.MustCompile(`(?m)^organization1\.project1\.` + name + `\s+(\S+)\s.*?\s(yes|no|-)\s+(\S+)`).
		FindStringSubmatch(string(out))
	if line == nil {
		t.Fatalf("status has no line for %s:\n%s", name, out)
	}
	return line[1], line[2], line[3]
}

// waitState waits until an instance is in a state, at most 20 s, and returns how long it took.
func (e env) waitState(t *testing.T, name, want string) time.Duration {
	t.Helper()
	start := time.Now()
	for time.Since(start) < 20*time.Second {
		if state, _, _ := e.instanceLine(t, name); state == want {
			return time.Since(start)
		}
		time.Sleep(100 * time.Millisecond)
	}
	state, background, connections := e.instanceLine(t, name)
	t.Fatalf("%s is %s (background %s, connections %s) after 20 s, want %s", name, state, background, connections, want)
	return 0
}

// waitConnections waits until a running instance has these connections, at most 20 s.
func (e env) waitConnections(t *testing.T, name, want string) {
	t.Helper()
	var state, connections string
	for start := time.Now(); time.Since(start) < 20*time.Second; time.Sleep(100 * time.Millisecond) {
		if state, _, connections = e.instanceLine(t, name); state == "running" && connections == want {
			return
		}
	}
	t.Fatalf("%s is %s with the connections %s after 20 s, want %s", name, state, connections, want)
}

// held starts a `caspian shell` that sleeps in an instance, which is a connection to it until the
// returned process ends or is killed.
func (e env) held(t *testing.T, repo, name string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(e.caspian, "-C", repo, "shell", name, "--", "sleep", "300")
	cmd.Env = e.environ()
	var said bytes.Buffer
	cmd.Stderr = &said
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("the shell held in %s said:\n%s", name, said.String())
		}
	})
	return cmd
}

func TestBackgroundAndConnections(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)

	// create starts nothing, and says what does.
	out, ok := e.timed(t, "-C", repo, "create", "main")
	if !ok || !strings.Contains(out, "Created  organization1.project1.main") || strings.Contains(out, "Started") ||
		!strings.Contains(out, "caspian shell main") || !strings.Contains(out, "caspian start main") {
		t.Fatalf("create creates the instance and starts nothing:\n%s", out)
	}
	if state, _, _ := e.instanceLine(t, "main"); state != "stopped" {
		t.Fatalf("after create, main is %s, want stopped", state)
	}

	// A shell starts the stopped instance, says so on standard error, and the instance stops
	// when the shell ends. That is the usual case, so the line says nothing more about it.
	stdout, stderr, code := e.shell(t, repo, "", "main", "--", "hostname")
	if stdout != "project1-main\n" || code != 0 || !strings.Contains(stderr, "Started  organization1.project1.main") ||
		strings.Contains(stderr, "last connection") || strings.Contains(stderr, "background") {
		t.Errorf("a shell on a stopped instance: %q, exit %d, standard error:\n%s", stdout, code, stderr)
	}
	t.Logf("BACKGROUND main stopped %.1f s after its shell ended", e.waitState(t, "main", "stopped").Seconds())

	// ssh starts it too, and a connection that arrives while it stops waits and starts it again.
	if got, stderr, ok := e.ssh(t, "project1.main.caspian", "hostname"); !ok || got != "project1-main" ||
		!strings.Contains(stderr, "Started") {
		t.Errorf("ssh to a stopped instance: %q\n%s", got, stderr)
	}
	if got, stderr, ok := e.ssh(t, "project1.main.caspian", "hostname"); !ok || got != "project1-main" {
		t.Errorf("ssh to an instance that stops: %q\n%s", got, stderr)
	}
	e.waitState(t, "main", "stopped")

	// Two connections at the same time start it once, and both connect.
	var both sync.WaitGroup
	codes := make([]int, 2)
	for i := range codes {
		both.Add(1)
		go func() {
			defer both.Done()
			_, _, codes[i] = e.shell(t, repo, "", "main", "--", "true")
		}()
	}
	both.Wait()
	if codes[0] != 0 || codes[1] != 0 {
		t.Errorf("two shells at the same time on a stopped instance: exit %d and %d", codes[0], codes[1])
	}
	e.waitState(t, "main", "stopped")

	// A connection starts it, start puts it in the background while that connection is open,
	// and the connection ends: the instance runs on in the background, also after the 5 s that
	// an instance waits for its first connection.
	first := e.held(t, repo, "main")
	e.waitConnections(t, "main", "shell")
	if out, ok := e.timed(t, "-C", repo, "start", "main"); !ok || !strings.Contains(out, "in the background") {
		t.Fatalf("start of an instance that a connection started:\n%s", out)
	}
	_ = first.Process.Kill()
	_ = first.Wait()
	e.waitConnections(t, "main", "-")
	time.Sleep(7 * time.Second)
	if state, background, connections := e.instanceLine(t, "main"); state != "running" || background != "yes" ||
		connections != "-" {
		t.Errorf("7 s after its connection ended, an instance that start put in the background is %s "+
			"(background %s, connections %s)", state, background, connections)
	}
	if out, ok := e.timed(t, "-C", repo, "stop", "main"); !ok {
		t.Fatalf("stop main:\n%s", out)
	}
	e.waitState(t, "main", "stopped")

	// start puts it in the background: it runs without a connection, and after one.
	if out, ok := e.timed(t, "-C", repo, "start", "main"); !ok || !strings.Contains(out, "in the background") {
		t.Fatalf("start main:\n%s", out)
	}
	if _, _, code := e.shell(t, repo, "", "main", "--", "true"); code != 0 {
		t.Error("a shell in an instance in the background")
	}
	time.Sleep(2 * time.Second)
	if state, background, _ := e.instanceLine(t, "main"); state != "running" || background != "yes" {
		t.Errorf("after a shell, an instance in the background is %s (background %s)", state, background)
	}

	// stop with a connection open takes it out of the background and waits for the connection;
	// a connection whose process is killed counts as closed.
	shell := e.held(t, repo, "main")
	e.waitConnections(t, "main", "shell")
	out, ok = e.timed(t, "-C", repo, "stop", "main")
	if !ok || !strings.Contains(out, "when 1 connection closes: shell") ||
		!strings.Contains(out, "caspian stop --now main") {
		t.Errorf("stop with a connection open:\n%s", out)
	}
	if state, background, _ := e.instanceLine(t, "main"); state != "running" || background != "no" {
		t.Errorf("after stop with a connection open, main is %s (background %s), want running and no", state, background)
	}
	// start on a running instance puts it back; stop takes it out again.
	if out, ok := e.timed(t, "-C", repo, "start", "main"); !ok || !strings.Contains(out, "in the background") {
		t.Errorf("start on a running instance:\n%s", out)
	}
	if _, background, _ := e.instanceLine(t, "main"); background != "yes" {
		t.Errorf("after start on a running instance, background is %s", background)
	}
	e.timed(t, "-C", repo, "stop", "main")
	_ = shell.Process.Kill()
	_ = shell.Wait()
	t.Logf("BACKGROUND main stopped %.1f s after its last connection was killed",
		e.waitState(t, "main", "stopped").Seconds())

	// stop --now closes the connections, a shell's and an SSH session's, and stops at once.
	shell = e.held(t, repo, "main")
	e.waitConnections(t, "main", "shell")
	session := e.sshCommand("project1.main.caspian", "sleep 300")
	if err := session.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Process.Kill(); _ = session.Wait() })
	e.waitConnections(t, "main", "shell,ssh")
	if out, _ := e.run(t, "-C", repo, "status", "main"); !strings.Contains(out, "connections") ||
		!strings.Contains(out, "shell, ssh") || !strings.Contains(out, "it stops when its last connection closes") {
		t.Errorf("the card names the connections:\n%s", out)
	}
	if out, ok := e.timed(t, "-C", repo, "stop", "--now", "main"); !ok || !strings.Contains(out, "Stopped") {
		t.Errorf("stop --now:\n%s", out)
	}
	if state, _, _ := e.instanceLine(t, "main"); state != "stopped" {
		t.Errorf("after stop --now, main is %s", state)
	}
	_ = shell.Wait()
	_ = session.Wait()

	// restart leaves a stopped instance running in the background.
	if out, ok := e.timed(t, "-C", repo, "restart", "main"); !ok || !strings.Contains(out, "in the background") {
		t.Fatalf("restart of a stopped instance:\n%s", out)
	}
	if state, background, _ := e.instanceLine(t, "main"); state != "running" || background != "yes" {
		t.Errorf("after restart, main is %s (background %s)", state, background)
	}
	// Right after an ssh command ended, its connection may still be closing: restart looks a
	// second time, as stop does, and is not refused for it.
	e.inVM(t, "main", "true")
	if out, ok := e.timed(t, "-C", repo, "restart", "main"); !ok {
		t.Errorf("restart right after an ssh command ended:\n%s", out)
	}
	// With a connection open it refuses and names it; --now closes it.
	shell = e.held(t, repo, "main")
	e.waitConnections(t, "main", "shell")
	out, ok = e.run(t, "-C", repo, "restart", "main")
	if ok || !strings.Contains(out, "has 1 connection open: shell") ||
		!strings.Contains(out, "caspian restart --now main") {
		t.Errorf("restart with a connection open is refused:\n%s", out)
	}
	if out, ok := e.timed(t, "-C", repo, "restart", "--now", "main"); !ok || !strings.Contains(out, "Started") {
		t.Errorf("restart --now:\n%s", out)
	}
	_ = shell.Wait()
	if state, background, connections := e.instanceLine(t, "main"); state != "running" || background != "yes" ||
		connections != "-" {
		t.Errorf("after restart --now, main is %s (background %s, connections %s)", state, background, connections)
	}

	// The welcome has no notice about the background or the connections: an instance that
	// stops with its last connection is the usual case, not something to warn about.
	e.timed(t, "-C", repo, "stop", "main")
	e.waitState(t, "main", "stopped")
	welcome := e.onTerminal(t, repo, []string{"exit"}, "main")
	if strings.Contains(welcome, "last connection") || strings.Contains(welcome, "caspian start") {
		t.Errorf("the welcome of an instance that a shell started has a notice about it:\n%s", welcome)
	}
	e.waitState(t, "main", "stopped")

	// A connection never creates an instance.
	if _, ok := e.run(t, "-C", repo, "rm", "main", "--force"); !ok {
		t.Fatal("rm main")
	}
	_, stderr, code = e.shell(t, repo, "", "main", "--", "true")
	if code == 0 || !strings.Contains(stderr, "no instance") {
		t.Errorf("a shell on an instance that was removed: exit %d\n%s", code, stderr)
	}
}

// TestBackgroundGivesMemoryBack starts an instance by a shell beside one that has all of
// limits.memory: the first one has less while the shell lasts, and all of it again once the shell
// has ended and its instance has stopped.
func TestBackgroundGivesMemoryBack(t *testing.T) {
	b := newBalance(t)
	declareInstance(t, b.repo, "instance1", "resources:\n  memory: 2GB\n  memory_min: 1GB\n")
	b.started("main")
	if given := b.settled("main"); given != 8*gigabyte {
		t.Fatalf("alone, main is given %d MB, want its 8 GB", given>>20)
	}
	b.caspian("create", "instance1")
	shell := b.held(t, b.repo, "instance1")
	b.waitConnections(t, "instance1", "shell")
	if given := b.settled("main"); given != 6*gigabyte {
		t.Errorf("beside instance1, main is given %d MB, want 6 GB", given>>20)
	}
	_ = shell.Process.Kill()
	_ = shell.Wait()
	b.waitState(t, "instance1", "stopped")
	if given := b.settled("main"); given != 8*gigabyte {
		t.Errorf("after instance1's shell ended, main is given %d MB, want its 8 GB again", given>>20)
	}
}

// TestBootThatFails starts an instance whose boot hooks take longer than a boot may take. The
// start fails after the boot's time, the host process stops the instance, so that it keeps no
// memory, and the logs of that boot stay in the run folder's failed-boot folder, where the
// next start does not write.
func TestBootThatFails(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}
	// Three hooks that each sleep past a hook's 30 s: the guest ends each one, and reports that
	// it booted only after 90 s.
	const slowHooks = `mkdir -p /etc/caspian/boot.d && for n in 10 20 30; do
		printf "#!/bin/sh\necho hook $n runs\nsleep 100\n" > /etc/caspian/boot.d/$n-slow
		chmod 755 /etc/caspian/boot.d/$n-slow
	done`
	e.inVM(t, "main", "sudo sh -c '"+slowHooks+"'")
	if _, ok := e.run(t, "-C", repo, "stop", "--now", "main"); !ok {
		t.Fatal("stop --now main")
	}
	e.waitState(t, "main", "stopped")

	start := time.Now()
	_, stderr, code := e.shell(t, repo, "", "main", "--", "true")
	took := time.Since(start)
	kept := filepath.Join(e.runDir, "caspian", "organization1", "project1", "main", "failed-boot")
	t.Logf("BOOT that fails: the shell ended after %.1f s with exit %d:\n%s", took.Seconds(), code, stderr)
	const refusal = "did not boot within 1m0s and was stopped"
	if code == 0 || !strings.Contains(stderr, refusal) || !strings.Contains(stderr, kept) {
		t.Errorf("a shell on an instance that does not boot says so and names the kept logs:\n%s", stderr)
	}
	if took < 55*time.Second || took > 80*time.Second {
		t.Errorf("the start failed after %.1f s, want about 60 s", took.Seconds())
	}
	if state, _, _ := e.instanceLine(t, "main"); state != "stopped" {
		t.Errorf("after a boot that failed, main is %s, want stopped", state)
	}
	console, err := os.ReadFile(filepath.Join(kept, "console.log"))
	if err != nil || !strings.Contains(string(console), "hook 10 runs") {
		t.Errorf("the kept console log has the boot's lines: %v\n%s", err, lastLines(string(console), 8))
	}
	out, _ := e.run(t, "-C", repo, "logs", "main")
	if !strings.Contains(out, "the last boot that failed: its logs are in "+kept) {
		t.Errorf("caspian logs names the kept logs:\n%s", lastLines(out, 12))
	}
}

// TestOneInstanceAfterTheOther closes one instance and opens another at once, under a limit
// that fits one of the two at a time: the second start waits for the first's stop, and gets its
// memory, instead of being refused.
func TestOneInstanceAfterTheOther(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	addLayer(t, repo, "memory", "resources:\n  memory: 6GB\n  memory_min: 5GB\n")
	declareInstance(t, repo, "instance1", "")
	for _, name := range []string{"main", "instance1"} {
		if out, ok := e.run(t, "-C", repo, "create", name); !ok {
			t.Fatalf("create %s: %s", name, out)
		}
	}
	for round := 1; round <= 3; round++ {
		for _, name := range []string{"main", "instance1"} {
			start := time.Now()
			stdout, stderr, code := e.shell(t, repo, "", name, "--", "hostname")
			if code != 0 || stdout != "project1-"+name+"\n" {
				t.Fatalf("round %d, a shell in %s right after the other one's ended: exit %d:\n%s", round, name, code, stderr)
			}
			t.Logf("AFTER the other: round %d, %s answered in %.1f s", round, name, time.Since(start).Seconds())
		}
	}
}

// TestAForwardedPortDuringTheBoot starts an instance while a program on the host connects to its
// forwarded port again and again, as a browser's page does: a connection that comes before the
// guest has booted must not stop the instance.
func TestAForwardedPortDuringTheBoot(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()
	// A fixed host port belongs to one instance, so it goes in the instance's section.
	declareInstance(t, repo, "main",
		fmt.Sprintf("services:\n  web:\n    network:\n      ports:\n        8000: %d\n", port))
	if out, ok := e.run(t, "-C", repo, "create", "main"); !ok {
		t.Fatalf("create main: %s", out)
	}
	for round := 1; round <= 3; round++ {
		stop := make(chan struct{})
		var tried sync.WaitGroup
		tried.Add(1)
		go func() {
			defer tried.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second); err == nil {
					_ = conn.Close()
				}
				time.Sleep(2 * time.Millisecond)
			}
		}()
		stdout, stderr, code := e.shell(t, repo, "", "main", "--", "hostname")
		close(stop)
		tried.Wait()
		if code != 0 || stdout != "project1-main\n" {
			t.Fatalf("round %d, a shell while the forwarded port is tried: exit %d:\n%s", round, code, stderr)
		}
		e.waitState(t, "main", "stopped")
	}
}
