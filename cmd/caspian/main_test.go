// Tests for the command-line entry point of the host CLI.
//
// These tests need no VM. They check the version, unknown commands, `caspian config show`,
// `check` and `defaults`, inside a project and outside one, and that `config check` and
// `secret ls` cover every instance's file.
package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"caspian/internal/config"
	"caspian/internal/secrets"
	"caspian/internal/state"
)

func TestRunVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d, want 0", code)
	}
	// The first line stays "caspian <version>" for scripts.
	got := stdout.String()
	if !strings.HasPrefix(got, "caspian dev\n") || !strings.Contains(got, "\n  built with        go") ||
		!strings.Contains(got, "a development build has no component manifest") || strings.Contains(got, "initramfs") {
		t.Fatalf("stdout:\n%s", got)
	}
}

func TestRunUnknownCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"frobnicate"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit code %d, want 2", code)
	}
	want := "error: unknown command \"frobnicate\"\n help: run `caspian --help` to see its commands\n"
	if stderr.String() != want {
		t.Fatalf("stderr %q, want %q", stderr.String(), want)
	}
}

// setupProject writes a minimal project in a new home folder, sets HOME to
// it and returns the setup repository's folder.
func setupProject(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := filepath.Join(home, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "project:\n  org: personal\n  name: project1\n  image: \"project1:1\"\n  containerfile: ./Containerfile\n"
	if err := os.WriteFile(filepath.Join(repo, "caspian.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	// The personal org, with the org.yaml that names its secrets folder.
	if err := config.EnsureOrg(state.Home{User: home, Dir: filepath.Join(home, ".caspian")}, "personal"); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestConfigShowAndCheck(t *testing.T) {
	repo := setupProject(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-C", repo, "config", "show", "main"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	if !strings.HasPrefix(stdout.String(), "# personal.project1.main") ||
		!strings.Contains(stdout.String(), `image: "project1:1"`) {
		t.Errorf("config show printed:\n%s", stdout.String())
	}
	stdout.Reset()
	if code := run([]string{"-C", repo, "config", "show", "--raw"}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "the entries before Caspian builds them") ||
		!strings.Contains(stdout.String(), "      - source: defaults.yaml") {
		t.Errorf("config show --raw printed: %d\n%s%s", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := run([]string{"-C", repo, "config", "check"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "ok  ~/repo/caspian.yaml") ||
		!strings.Contains(stdout.String(), "ok  ~/.caspian/orgs/personal/org.yaml") {
		t.Errorf("config check printed:\n%s", stdout.String())
	}
}

// TestConfigCheckAndSecretsCoverInstances checks that config check loads
// every declared instance, and that secret ls counts a secret that only an
// instance uses as used.
func TestConfigCheckAndSecretsCoverInstances(t *testing.T) {
	repo := setupProject(t)
	writeFile(t, filepath.Join(repo, "caspian.access.yaml"), `instances:
  access:
    services:
      mine:
        http:
          hosts: [git.example]
          token: $secret.mine
          allow: ["GET /status"]
        network:
          allow: [git.example]
`)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-C", repo, "config", "check"}, &stdout, &stderr); code != 1 ||
		!strings.Contains(stderr.String(), "instance access: ") || !strings.Contains(stderr.String(), "mine") {
		t.Errorf("config check refuses an instance's missing secret: %d %s", code, stderr.String())
	}
	// show says it too, and shows the configuration all the same.
	stderr.Reset()
	if code := run([]string{"-C", repo, "config", "show", "access"}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stderr.String(), "a secret that is not stored yet: mine") ||
		!strings.Contains(stderr.String(), "`caspian secret set personal mine`") ||
		!strings.Contains(stdout.String(), "token: $secret.mine") {
		t.Errorf("config show warns of an instance's missing secret: %d\n%s%s", code, stdout.String(), stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"-C", repo, "config", "show"}, &stdout, &stderr); code != 0 || stderr.Len() > 0 {
		t.Errorf("main uses no secret, and show has nothing to say: %d %s", code, stderr.String())
	}
	stdout.Reset()
	home, err := state.DefaultHome()
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.Set(home.OrgSecrets("personal"), "mine", "real-value", "placeholder-mine"); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"-C", repo, "config", "check"}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "ok  ~/repo/caspian.access.yaml") ||
		strings.Count(stdout.String(), "~/repo/caspian.yaml") != 1 {
		t.Errorf("config check lists each file once, the instance's included: %d\n%s%s", code, stdout.String(),
			stderr.String())
	}
	stdout.Reset()
	if code := run([]string{"-C", repo, "secret", "ls"}, &stdout, &stderr); code != 0 {
		t.Fatalf("secret ls: %d %s", code, stderr.String())
	}
	if fields := strings.Fields(stdout.String()); !slices.Contains(fields, "mine") ||
		fields[slices.Index(fields, "mine")+1] != "yes" {
		t.Errorf("a secret only an instance uses is used:\n%s", stdout.String())
	}
}

func TestConfigWithoutProject(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-C", t.TempDir(), "config", "show"}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "no caspian.yaml") || !strings.Contains(stderr.String(), "caspian init") {
		t.Errorf("stderr %q", stderr.String())
	}
}

func TestConfigDefaults(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"config", "defaults"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	defaults := stdout.String()
	if !strings.Contains(defaults, "# ---- defaults.yaml ----\nresources:") || !strings.Contains(defaults, "\nbuild:") ||
		!strings.Contains(defaults, "# ---- modules/gitlab.yaml ----") || !strings.Contains(defaults, "gitlab.api:") {
		t.Errorf("stdout %q", stdout.String())
	}
}
