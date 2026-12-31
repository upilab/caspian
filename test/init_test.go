//go:build linux

// System test of a project as `caspian init` writes it.
//
// These tests need KVM and run on the test machine. They check that a new project starts as `caspian
// init` writes it, with the tool its caspian.yaml names, that a second instance declared in a file
// beside caspian.yaml starts beside main with its own settings, and that the VM's
// /etc/caspian/config.yaml is what `caspian config show` prints on the host.
package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitProjectStarts(t *testing.T) {
	e := setup(t)
	if out, ok := e.run(t, "org", "add", "organization1"); !ok {
		t.Fatalf("org add organization1:\n%s", out)
	}
	repo := filepath.Join(e.home, "project1-caspian")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, ok := e.run(t, "--org", "organization1", "-C", repo, "init"); !ok ||
		!strings.Contains(out, "caspian.yaml") || !strings.Contains(out, ".gitignore") {
		t.Fatalf("init:\n%s", out)
	}
	if out, ok := e.run(t, "-C", repo, "config", "check"); !ok {
		t.Fatalf("config check of a new project:\n%s", out)
	}

	// main, as init writes it: the image installs developer-basic, the tool
	// that caspian.yaml names.
	if out, ok := e.created(t, "-C", repo, "create", "main"); !ok ||
		!strings.Contains(out, "Started  organization1.project1.") {
		t.Fatalf("create main:\n%s", lastLines(out, 30))
	}
	if got := e.inVM(t, "main", "caspian-guest tools install && command -v git vim curl"); !strings.Contains(got,
		"Installed  developer-basic") || !strings.Contains(got, "/usr/bin/git") {
		t.Errorf("the image installed the configured tool:\n%s", got)
	}
	stdout, stderr, code := e.shell(t, repo, "", "main", "--", "bash", "-c", "whoami && pwd")
	if code != 0 || strings.TrimSpace(stdout) != "dev\n/work" {
		t.Errorf("caspian shell (exit %d): %q %s", code, stdout, stderr)
	}

	// The VM's configuration is what config show prints, after its header.
	show, ok := e.run(t, "-C", repo, "config", "show", "main")
	if !ok {
		t.Fatalf("config show main:\n%s", show)
	}
	inVM := e.inVM(t, "main", "cat /etc/caspian/config.yaml")
	if !strings.HasPrefix(inVM, "# The configuration of organization1.project1.main") ||
		!strings.HasSuffix(inVM, strings.TrimSpace(show)) {
		t.Errorf("/etc/caspian/config.yaml is not what config show prints:\n%s\n---\n%s", inVM, show)
	}

	// A second instance, declared with settings of its own in a file beside
	// caspian.yaml, starts beside main.
	other := "instances:\n  second:\n    resources:\n      cpu: 1\n"
	if err := os.WriteFile(filepath.Join(repo, "caspian.other.yaml"), []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, ok := e.created(t, "-C", repo, "create", "second"); !ok {
		t.Fatalf("create second:\n%s", lastLines(out, 30))
	}
	if got := e.inVM(t, "second", "nproc"); got != "1" {
		t.Errorf("second has %q vCPUs, want its own 1", got)
	}
	if got := e.inVM(t, "main", "nproc"); got != "2" {
		t.Errorf("main has %q vCPUs, want the project's 2", got)
	}
	if out, _ := e.run(t, "-C", repo, "status"); strings.Count(out, "running") != 2 {
		t.Errorf("status shows main and second running:\n%s", out)
	}
}
