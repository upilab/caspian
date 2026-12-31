//go:build linux

// System test of the instance lifecycle on the example project.
//
// These tests need KVM and run on the test machine, with the setup of image_test.go. They check
// create, admission by memory, status, stop, recreate (keeping /work and the home) and rm with
// its typed confirmation.
package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// inVM runs a shell command in a running instance of project1 over
// SSH, by its full SSH name, and returns its output and error output
// together. ssh's own warnings are left out.
func (e env) inVM(t *testing.T, instance, command string) string {
	t.Helper()
	out, err := e.sshCommand("organization1.project1."+instance+".caspian", command, "-o",
		"LogLevel=ERROR").CombinedOutput()
	if err != nil {
		t.Errorf("in %s: %s: %v: %s", instance, command, err, out)
	}
	return strings.TrimSpace(string(out))
}

// created runs a `caspian create` command line and then the same line with `start`, for the
// tests that need the new instance running in the background: `create` alone starts nothing. It
// returns what both wrote, and whether both worked.
func (e env) created(t *testing.T, args ...string) (string, bool) {
	t.Helper()
	out, ok := e.timed(t, args...)
	if !ok {
		return out, false
	}
	start := slices.Clone(args)
	start[slices.Index(start, "create")] = "start"
	more, ok := e.timed(t, start...)
	return out + more, ok
}

// timed runs caspian and logs how long it took.
func (e env) timed(t *testing.T, args ...string) (string, bool) {
	t.Helper()
	start := time.Now()
	out, ok := e.run(t, args...)
	t.Logf("%s took %.1f s", strings.Join(args[2:], " "), time.Since(start).Seconds())
	return out, ok
}

func TestInstanceLifecycle(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	// Two instances of 2GB fit in 5GB; a third does not, because each needs its 2GB at least.
	// The builder VM, which could run with less, needs 2GB at least here too.
	writeHostFile(t, e.home, "5GB", "")
	addLayer(t, repo, "minimum", "resources:\n  memory_min: 2GB\n")
	addLayer(t, repo, "build", "build:\n  resources:\n    memory_min: 2GB\n")

	// An instance is declared in a section of its own, whose settings replace
	// the project's: instance1 has one vCPU, main and instance2 have the
	// project's two.
	declareInstance(t, repo, "instance1", "resources:\n  cpu: 1\n")
	declareInstance(t, repo, "instance2", "")
	// A folder inside the setup repository may be shared; it is outside the
	// caspian folder, so what the VMs write there changes no build. ./docs,
	// written first, goes inside /shared, so it is mounted after it.
	config := filepath.Join(repo, "caspian.yaml")
	addLayer(t, repo, "mounts", "mounts:\n  folders: [./docs:/shared/docs, ./shared:/shared]\n")
	if err := os.MkdirAll(filepath.Join(repo, "shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "docs", "readme"), []byte("docs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, ok := e.run(t, "-C", repo, "create", "instance3"); ok || !strings.Contains(out, "has no instance instance3") ||
		!strings.Contains(out, "declare it under instances:") {
		t.Errorf("an instance that no file declares is refused, saying where to declare it:\n%s", out)
	}
	if out, ok := e.created(t, "-C", repo, "create", "main"); !ok ||
		!strings.Contains(out, "Started  organization1.project1.") {
		t.Fatal("create main")
	}
	if _, ok := e.created(t, "-C", repo, "create", "instance1"); !ok {
		t.Fatal("create instance1")
	}
	if got := e.inVM(t, "instance1", "nproc"); got != "1" {
		t.Errorf("instance1's own section gives it %q vCPUs, want 1", got)
	}
	if got := e.inVM(t, "main", "nproc"); got != "2" {
		t.Errorf("main has the project's %q vCPUs, want 2", got)
	}
	// A third instance is created, since that starts nothing. Its start beyond limits.memory is
	// refused, and so is the builder, a VM of its own; both say what runs, with what each has
	// and occupies, and how to make room.
	runs := regexp.MustCompile(`organization1\.project1\.instance1\s+has 2GB, occupies \d+MB`)
	if out, ok := e.run(t, "-C", repo, "create", "instance2"); !ok || strings.Contains(out, "Started") {
		t.Errorf("create instance2 creates it and starts nothing:\n%s", out)
	}
	out, ok := e.run(t, "-C", repo, "start", "instance2")
	if ok || !strings.Contains(out, "organization1.project1.instance2 needs at least 2GB (its memory_min), "+
		"but only 1GB of limits.memory (5GB) is free or can be freed") ||
		!runs.MatchString(out) || !strings.Contains(out, "help: stop an instance to free its memory") {
		t.Errorf("a third instance beyond limits.memory is refused, listing what runs:\n%s", out)
	}
	out, ok = e.run(t, "-C", repo, "image", "build", "--force")
	const builder = "building organization1/project1:1 runs a builder VM that needs at least 2GB of memory"
	if ok || !strings.Contains(out, builder) || !runs.MatchString(out) ||
		!strings.Contains(out, "build.resources.memory_min") {
		t.Errorf("a build whose builder does not fit is refused, listing what runs:\n%s", out)
	}
	if out, _ := e.run(t, "-C", repo, "status"); strings.Count(out, "running") != 2 {
		t.Errorf("status shows two running instances:\n%s", out)
	}
	// From a folder that is no setup repository (the test's own), by name.
	if out, _ := e.run(t, "status"); strings.Count(out, "running") != 2 {
		t.Errorf("status from anywhere shows both instances:\n%s", out)
	}
	if out, ok := e.run(t, "stop", "instance1"); !ok ||
		!strings.Contains(out, "Stopped  organization1.project1.instance1") {
		t.Errorf("stop by name from anywhere:\n%s", out)
	}
	if got := e.inVM(t, "main", "cat /shared/docs/readme"); got != "docs" {
		t.Errorf("a folder written before the one it is inside is mounted after it: %q", got)
	}
	e.inVM(t, "main", "echo written > /shared/by-the-vm")
	if _, err := os.Stat(filepath.Join(repo, "shared", "by-the-vm")); err != nil {
		t.Errorf("the VM writes into the shared folder inside the setup repository: %v", err)
	}
	// Nor does caspian.yaml, which is outside it too.
	if f, err := os.OpenFile(config, os.O_APPEND|os.O_WRONLY, 0); err != nil {
		t.Fatal(err)
	} else if _, err := f.WriteString("# edited after the build\n"); err != nil || f.Close() != nil {
		t.Fatal(err)
	}
	if out, ok := e.run(t, "start", "instance1"); !ok || !strings.Contains(out, "Started  organization1.project1.") ||
		strings.Contains(out, "changed since") {
		t.Errorf("start by name from anywhere, the image unchanged by the shared folder and caspian.yaml:\n%s", out)
	}
	if got := e.inVM(t, "main", "hostname"); got != "project1-main" {
		t.Errorf("hostname %q", got)
	}

	// Changes in /work and the home survive recreate; changes outside do not.
	e.inVM(t, "main", "echo kept > /work/marker && echo kept > ~/home-marker && sudo touch /opt/outside")
	hostKey, _ := os.ReadFile(filepath.Join(e.home, "state", "caspian", "organization1", "project1", "main",
		"ssh_host_ed25519_key.pub"))
	if _, ok := e.run(t, "-C", repo, "stop", "instance1"); !ok {
		t.Error("stop instance1")
	}
	// A new image version makes main behind until it is recreated. Its build
	// runs while main does, so the builder gets 2GB, which fit beside main.
	data, _ := os.ReadFile(config)
	bumped := strings.Replace(string(data), `"project1:1"`, `"project1:2"`, 1)
	if err := os.WriteFile(config, []byte(bumped), 0o644); err != nil {
		t.Fatal(err)
	}
	addLayer(t, repo, "build", "build:\n  resources:\n    memory: 2GB\n")
	if out, _ := e.run(t, "-C", repo, "status"); !strings.Contains(out, "organization1/project1:1 (behind: 2)") {
		t.Errorf("status marks main as behind:\n%s", out)
	}
	if out, ok := e.timed(t, "-C", repo, "recreate", "main", "--force"); !ok ||
		!strings.Contains(out, "organization1/project1:2") {
		t.Fatal("recreate main moves it to project1:2")
	}
	check := "cat /work/marker ~/home-marker; test -e /opt/outside && echo present || echo gone"
	if got := e.inVM(t, "main", check); got != "kept\nkept\ngone" {
		t.Errorf("after recreate, /work and the home are kept and /opt is new: %q", got)
	}
	newKey, _ := os.ReadFile(filepath.Join(e.home, "state", "caspian", "organization1", "project1", "main",
		"ssh_host_ed25519_key.pub"))
	if len(hostKey) == 0 || string(hostKey) != string(newKey) {
		t.Error("the SSH host key survives recreate")
	}
	running := regexp.MustCompile(`organization1.project1.main\s+running\s+organization1/project1:2\s`)
	if out, _ := e.run(t, "-C", repo, "status"); !running.MatchString(out) {
		t.Errorf("after recreate main runs project1:2 and is not behind:\n%s", out)
	}
	if _, ok := e.timed(t, "-C", repo, "start", "instance1"); !ok {
		t.Error("start instance1 again")
	}

	// delete asks for the instance's name.
	cmd := exec.Command(e.caspian, "-C", repo, "rm", "instance1")
	cmd.Env, cmd.Stdin = e.environ(), strings.NewReader("wrong\n")
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "did not match") {
		t.Errorf("delete with the wrong name is refused: %s", out)
	}
	cmd = exec.Command(e.caspian, "-C", repo, "rm", "instance1")
	cmd.Env, cmd.Stdin = e.environ(), strings.NewReader("instance1\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("delete with the name: %v: %s", err, out)
	}
	for _, name := range []string{"main", "instance2"} {
		if _, ok := e.run(t, "-C", repo, "rm", name, "--force"); !ok {
			t.Errorf("delete --force %s", name)
		}
	}
	if out, _ := e.run(t, "-C", repo, "status"); strings.Contains(out, "organization1.project1.") {
		t.Errorf("no instance is left:\n%s", out)
	}
}
