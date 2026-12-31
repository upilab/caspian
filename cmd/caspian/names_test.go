// Tests for finding instances by name, in a setup repository and elsewhere.
//
// These tests need no VM. They check names from any folder, the instance `caspian create` makes
// and main without a name, `caspian status` from any folder, one folder per project, destructive
// commands that stay in their project, an instance's own warnings, and the project's schema for
// editors, which the commands keep up to date.
package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/config"
	"caspian/internal/state"
)

// instancesOnMachine writes the setup repositories of organization1.project1
// and organization1.project2 and the records of organization1.project1.main,
// organization1.project1.instance1 and organization1.project2.main under
// a temporary HOME, which it returns with a folder that is no setup
// repository.
func instancesOnMachine(t *testing.T) (home, elsewhere string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(home, "run"))
	writeFile(t, filepath.Join(home, ".caspian", "orgs", "organization1", "org.yaml"), "")
	for _, id := range []string{"organization1.project1.main", "organization1.project2.main",
		"organization1.project1.instance1"} {
		parts := strings.Split(id, ".")
		setup := filepath.Join(home, parts[1])
		writeFile(t, filepath.Join(setup, "caspian.yaml"), projectYAML(parts[1], ""))
		writeFile(t, filepath.Join(setup, "Containerfile"), "FROM caspian/1/ubuntu:26.04\n")
		if parts[2] != "main" {
			// Declared, as it must be.
			writeFile(t, filepath.Join(setup, "caspian."+parts[2]+".yaml"), "instances:\n  "+parts[2]+": {}\n")
		}
		record := `{"org": "` + parts[0] + `", "project": "` + parts[1] + `", "name": "` + parts[2] +
			`", "image": "organization1/` + parts[1] + `:1", "setup_dir": "` + setup + `"}`
		writeFile(t, filepath.Join(home, "state", "caspian", parts[0], parts[1], parts[2], "instance.json"), record)
	}
	return home, t.TempDir()
}

// projectYAML returns the caspian.yaml of a project of organization1, with
// more lines after it.
func projectYAML(name, more string) string {
	return "project:\n  org: organization1\n  name: " + name + "\n  image: \"" + name + ":1\"\n" +
		"  containerfile: ./Containerfile\n" + more
}

// wantError checks that err holds want.
func wantError(t *testing.T, what string, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: %v, want %q", what, err, want)
	}
}

func TestFindInstanceElsewhere(t *testing.T) {
	_, elsewhere := instancesOnMachine(t)
	g := &globals{dir: elsewhere}
	var out bytes.Buffer
	for name, want := range map[string]string{
		"instance1":                   "organization1.project1.instance1",
		"project2":                    "organization1.project2.main",
		"project1.main":               "organization1.project1.main",
		"organization1.project2.main": "organization1.project2.main",
	} {
		m, id, err := findInstance(g, name, &out)
		if err != nil || id.String() != want || m.Config.Project.Name != id.Project {
			t.Errorf("%s: %v %v (project %s), want %s", name, id, err, m.Config.Project.Name, want)
		}
	}
	for name, want := range map[string]string{
		"main": "main means several instances; say which one:\n" +
			"  organization1.project1.main\n  organization1.project2.main",
		"project1": "project1 means several instances; say which one:\n" +
			"  organization1.project1.instance1\n  organization1.project1.main",
		"":          "there are several instances on this machine; say which one:",
		"instance2": "there is no instance instance2",
	} {
		_, _, err := findInstance(g, name, &out)
		wantError(t, name, err, want)
	}
}

func TestFindInstanceInASetupRepository(t *testing.T) {
	home, _ := instancesOnMachine(t)
	project1, project2 := &globals{dir: filepath.Join(home, "project1")}, &globals{dir: filepath.Join(home, "project2")}
	var out bytes.Buffer
	for _, c := range []struct {
		g          *globals
		name, want string
	}{
		{project1, "main", "organization1.project1.main"},     // its own main, though organization1.project2 has one too
		{project1, "project2", "organization1.project2.main"}, // not its own: any instance on the machine
		{project2, "", "organization1.project2.main"},         // no name: its one instance
	} {
		if _, id, err := findInstance(c.g, c.name, &out); err != nil || id.String() != c.want {
			t.Errorf("%q: %v %v, want %s", c.name, id, err, c.want)
		}
	}
	_, _, err := findInstance(project1, "", &out)
	wantError(t, "no name", err,
		"organization1.project1 has several instances; say which one:\n"+
			"  organization1.project1.instance1\n  organization1.project1.main")
}

func TestNewInstanceID(t *testing.T) {
	home, elsewhere := instancesOnMachine(t)
	for _, project := range []string{"project1", "project2"} {
		writeFile(t, filepath.Join(home, project, "caspian.instance2.yaml"), "instances:\n  instance2: {}\n")
	}
	var out bytes.Buffer
	for _, c := range []struct {
		dir, name, want string
	}{
		{filepath.Join(home, "project1"), "instance2", "organization1.project1.instance2"},
		{elsewhere, "project2.instance2", "organization1.project2.instance2"}, // a project Caspian knows, from anywhere
		{elsewhere, "organization1.project1.instance2", "organization1.project1.instance2"},
	} {
		m, id, err := newInstanceID(&globals{dir: c.dir}, c.name, &out)
		if err != nil || id.String() != c.want || m.SetupDir != filepath.Join(home, id.Project) {
			t.Errorf("%s in %s: %v %v (%s)", c.name, c.dir, id, err, m.SetupDir)
		}
	}
	// An instance that no file declares is refused.
	_, _, err := newInstanceID(&globals{dir: filepath.Join(home, "project1")}, "instance3", &out)
	wantError(t, "an undeclared instance", err, "~/project1 has no instance instance3")
	_, _, err = newInstanceID(&globals{dir: elsewhere}, "instance2", &out)
	wantError(t, "a bare name elsewhere", err, "is not a project's setup repository")
	_, _, err = newInstanceID(&globals{dir: elsewhere}, "project3.instance2", &out)
	wantError(t, "an unknown project", err, "there is no project project3 that Caspian knows yet")
}

// `caspian create` without a name creates main, the project's default
// instance, of the setup repository it runs in.
func TestCreateWithoutANameIsMain(t *testing.T) {
	home, elsewhere := instancesOnMachine(t)
	var stdout, stderr bytes.Buffer
	// organization1.project1.main exists, so create stops before anything is built.
	if code := run([]string{"-C", filepath.Join(home, "project1"), "create"}, &stdout, &stderr); code != 1 ||
		!strings.Contains(stderr.String(), "instance organization1.project1.main exists") {
		t.Errorf("create in a setup repository means main: %d\n%s", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"-C", elsewhere, "create"}, &stdout, &stderr); code != 1 ||
		!strings.Contains(stderr.String(), "is not a project's setup repository") {
		t.Errorf("create elsewhere needs a setup repository or a name: %d\n%s", code, stderr.String())
	}
}

func TestStatusListsEveryInstanceFromAnyFolder(t *testing.T) {
	_, elsewhere := instancesOnMachine(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-C", elsewhere, "status"}, &stdout, &stderr); code != 0 {
		t.Fatalf("status: %s", stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[1], "organization1.project1.instance1 ") ||
		!strings.HasPrefix(lines[2], "organization1.project1.main ") ||
		!strings.HasPrefix(lines[3], "organization1.project2.main ") {
		t.Errorf("status:\n%s", stdout.String())
	}
	if !strings.Contains(lines[1], "stopped") {
		t.Errorf("a stopped instance: %s", lines[1])
	}
}

func TestOneFolderPerProject(t *testing.T) {
	home, elsewhere := instancesOnMachine(t)
	var out bytes.Buffer

	// A second folder for organization1.project1, while the first still names it.
	project1, copied := filepath.Join(home, "project1"), filepath.Join(home, "project1-copy")
	writeFile(t, filepath.Join(copied, "caspian.yaml"), readFile(t, filepath.Join(project1, "caspian.yaml")))
	writeFile(t, filepath.Join(copied, "Containerfile"), "FROM caspian/1/ubuntu:26.04\n")
	_, _, err := findInstance(&globals{dir: copied}, "main", &out)
	wantError(t, "a second folder", err, "organization1.project1 already has its setup repository in "+project1)

	// A moved folder takes over, and commands elsewhere follow it.
	project2, moved := filepath.Join(home, "project2"), filepath.Join(home, "project2-moved")
	if err := os.Rename(project2, moved); err != nil {
		t.Fatal(err)
	}
	if _, id, err := findInstance(&globals{dir: moved}, "", &out); err != nil ||
		id.String() != "organization1.project2.main" ||
		!strings.Contains(out.String(), "organization1.project2's setup repository  now "+moved) {
		t.Errorf("a moved folder: %v %v\n%s", id, err, out.String())
	}
	if m, _, err := findInstance(&globals{dir: elsewhere}, "project2", &out); err != nil || m.SetupDir != moved {
		t.Errorf("elsewhere, the new folder: %s %v", m.SetupDir, err)
	}

	// A project renamed while it has instances.
	renamed := strings.Replace(readFile(t, filepath.Join(project1, "caspian.yaml")), "name: project1",
		"name: renamed", 1)
	writeFile(t, filepath.Join(project1, "caspian.yaml"), renamed)
	_, _, err = findInstance(&globals{dir: project1}, "", &out)
	wantError(t, "a rename", err,
		"this folder is the setup repository of organization1.project1, whose instances (instance1, main)")
	_, _, err = findInstance(&globals{dir: elsewhere}, "project1.main", &out)
	wantError(t, "a rename, elsewhere", err,
		"now names organization1.renamed: rename it back to reach organization1.project1")
}

// readFile returns a file's content.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDestructiveCommandsStayInTheirProject(t *testing.T) {
	home, _ := instancesOnMachine(t)
	var out bytes.Buffer
	// project2 has no instance instance1; project1 has one. In project2's folder, delete is
	// strict: it never reaches project1's.
	project2 := &globals{dir: filepath.Join(home, "project2")}
	_, _, err := findInstanceWith(project2, "instance1", &out, lookup{strict: true})
	wantError(t, "strict", err, "organization1.project2 has no instance instance1")
	if _, id, err := findInstanceWith(project2, "project1.instance1", &out, lookup{strict: true}); err != nil ||
		id.String() != "organization1.project1.instance1" {
		t.Errorf("named with its project: %v %v", id, err)
	}
	// Not strict, as for start or shell, the machine's instance is found.
	if _, id, err := findInstance(project2, "instance1", &out); err != nil ||
		id.String() != "organization1.project1.instance1" {
		t.Errorf("not strict: %v %v", id, err)
	}
	// The confirmation names the instance in full.
	var stdout, stderr bytes.Buffer
	run([]string{"-C", filepath.Join(home, "project1"), "rm", "instance1"}, &stdout, &stderr)
	if !strings.Contains(stderr.String(), "(organization1.project1.instance1). Type the instance name (instance1)") {
		t.Errorf("prompt: %s", stderr.String())
	}
}

func TestToleranceAndLinks(t *testing.T) {
	home, elsewhere := instancesOnMachine(t)
	var out bytes.Buffer
	// A project whose folder is gone: stop and delete still reach it.
	if err := os.RemoveAll(filepath.Join(home, "project2")); err != nil {
		t.Fatal(err)
	}
	g := &globals{dir: elsewhere}
	_, _, err := findInstance(g, "project2.main", &out)
	wantError(t, "gone", err, "is gone (it has no caspian.yaml)")
	out.Reset()
	if m, id, err := findInstanceWith(g, "project2.main", &out, lookup{tolerant: true}); err != nil ||
		id.String() != "organization1.project2.main" || m.Config.Paths.State == "" ||
		!strings.Contains(out.String(), "warning:") {
		t.Errorf("tolerant: %v %v\n%s", id, err, out.String())
	}

	// The same folder through a link is the same setup repository.
	link := filepath.Join(home, "link-to-project1")
	if err := os.Symlink(filepath.Join(home, "project1"), link); err != nil {
		t.Fatal(err)
	}
	if _, id, err := findInstance(&globals{dir: link}, "main", &out); err != nil ||
		id.String() != "organization1.project1.main" {
		t.Errorf("through a link: %v %v", id, err)
	}
}

// TestAnInstancesWarningsAreShown checks that a warning that comes from an
// instance's own section, here a mount with an absolute path, is shown when a
// command takes that instance, once, and the project's is not repeated.
func TestAnInstancesWarningsAreShown(t *testing.T) {
	home, _ := instancesOnMachine(t)
	project1 := filepath.Join(home, "project1")
	writeFile(t, filepath.Join(project1, "caspian.yaml"), projectYAML("project1",
		"mounts:\n  folders: [/srv/project:/p]\n"))
	writeFile(t, filepath.Join(project1, "caspian.setup.yaml"),
		"instances:\n  setup:\n    mounts:\n      folders: [/srv/setup:/setup]\n")
	var out bytes.Buffer
	if _, _, err := newInstanceID(&globals{dir: project1}, "setup", &out); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "/srv/setup:/setup") != 1 || strings.Count(out.String(), "/srv/project:/p") != 1 {
		t.Errorf("the instance's warning and the project's, once each:\n%s", out.String())
	}
	out.Reset()
	if _, _, err := newInstanceID(&globals{dir: project1}, "instance2", &out); err == nil {
		t.Fatal("instance2 is not declared")
	}
	if strings.Contains(out.String(), "/srv/setup") {
		t.Errorf("another instance does not get its warning:\n%s", out.String())
	}
}

// A command that loads a project brings its schema for editors up to date, from the project's
// folder or by name from elsewhere, and so does the cleanup after an update, for every project
// that Caspian knows.
func TestProjectSchemaKeptUpToDate(t *testing.T) {
	user, elsewhere := instancesOnMachine(t)
	schema := func(project string) string {
		return filepath.Join(user, project, "caspian", ".caspian.schema.json")
	}
	stale := func(project string) bool {
		data, err := os.ReadFile(schema(project))
		return err != nil || string(data) == "{}\n"
	}
	for _, project := range []string{"project1", "project2"} {
		writeFile(t, schema(project), "{}\n") // an older release's
	}
	var out bytes.Buffer
	if code := run([]string{"-C", filepath.Join(user, "project1"), "config", "show"}, &out, &out); code != 0 ||
		stale("project1") {
		t.Errorf("config show in the project's folder brings its schema up to date (exit %d):\n%s", code, out.String())
	}
	if _, _, err := findInstance(&globals{dir: elsewhere}, "project2", &out); err != nil || stale("project2") {
		t.Errorf("a command that names the project from elsewhere brings its schema up to date: %v", err)
	}
	home, err := state.DefaultHome()
	if err != nil {
		t.Fatal(err)
	}
	paths, err := config.HostPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{"project1", "project2"} {
		writeFile(t, schema(project), "{}\n")
	}
	writeProjectSchemas(&out, home, paths)
	if stale("project1") || stale("project2") {
		t.Errorf("after an update, every project's schema is the new release's:\n%s", out.String())
	}
}
