// Tests of what completion checks and fills in, of the files that `caspian init` and `caspian org
// add` write, and of host.yaml.
//
// These tests need no VM. They use the org org1 and the project p1 of config_test.go.

package config

import (
	"bytes"
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"caspian/internal/state"
	"caspian/internal/tools"
	"caspian/internal/ui"
)

// writeFiles writes files under dir, creating their folders.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// loadError loads a project with the test's files and returns the error, or
// fails the test when the project loads.
func loadError(t *testing.T, files map[string]string) string {
	t.Helper()
	_, err := Load(projectFixture(t, files))
	if err == nil {
		t.Fatal("want an error")
	}
	return err.Error()
}

// What completion refuses, with the words the developer reads.
func TestCompletionRefusals(t *testing.T) {
	noImage := strings.Replace(testProjectYAML, "  image: \"p1:1\"\n", "", 1)
	for name, tc := range map[string]struct {
		project string
		want    []string
	}{
		"a token that is not a reference": {testProjectYAML + `
services:
  git:
    http:
      hosts: [git.example]
      token: glpat-real
`, []string{"caspian.yaml", "services.git.http.token"}},
		"a name for a machine without an IPv4 address": {testProjectYAML + `
services:
  lan:
    network:
      hosts:
        board: 10.0.0.300
`, []string{"caspian.yaml", "board", "not an IPv4 address"}},
		"a name for a machine with an IPv6 address": {testProjectYAML + `
services:
  lan:
    network:
      hosts:
        board: "fe80::1"
`, []string{"caspian.yaml", "board"}},
		"a machine named localhost": {testProjectYAML + `
services:
  lan:
    network:
      hosts:
        Localhost: 10.0.0.1
`, []string{"caspian.yaml", "localhost"}},
		"an unknown mount variable": {testProjectYAML + `
mounts:
  folders: [$home/x:/x]
`, []string{"caspian.yaml", "unknown variable"}},
		"a project without an image": {noImage, []string{"caspian.yaml", "project needs image"}},
		"the reserved project name": {strings.Replace(testProjectYAML, "name: p1", "name: images", 1),
			[]string{"reserved"}},
		// Caspian's own folders beside projects, such as _builds under
		// paths.run, start with _, which no project name may.
		"a project name that starts with _": {strings.Replace(testProjectYAML, "name: p1", "name: _builds", 1),
			[]string{"project.name"}},
		"an instance that sets the project's name": {testProjectYAML + `
instances:
  owner:
    project:
      name: other
`, []string{"caspian.yaml", "instances.owner.project has no key name: name is the project's"}},
		"an instance that sets build": {testProjectYAML + `
instances:
  owner:
    build:
      resources:
        cpu: 2
`, []string{"caspian.yaml", "instances.owner has no key build: build is the project's"}},
		"an instance that includes a file": {testProjectYAML + `
instances:
  owner:
    include: [./big.yaml]
`, []string{"caspian.yaml", "instances.owner has no key include: include is the project's"}},
	} {
		t.Run(name, func(t *testing.T) {
			err := loadError(t, map[string]string{projectFile: tc.project})
			for _, part := range tc.want {
				if !strings.Contains(err, part) {
					t.Errorf("error %q does not contain %q", err, part)
				}
			}
		})
	}
}

// An instance's name becomes a folder's name: one that no file declares is
// refused before it is used.
func TestInstanceNameThatIsAPath(t *testing.T) {
	opts := projectFixture(t, nil)
	for _, name := range []string{"../../other/evil", "org1.p1.owner"} {
		opts.Instance = name
		if _, err := Load(opts); err == nil || !strings.Contains(err.Error(), "has no instance") {
			t.Errorf("instance %q: %v", name, err)
		}
	}
}

// A project whose org is not on this machine, as in a setup repository cloned from another one,
// is refused with the command that creates the org; the personal org is created on first use, so a
// personal project loads without it.
func TestOrgNotOnTheMachine(t *testing.T) {
	other := strings.Replace(testProjectYAML, "  org: org1\n", "  org: acme\n", 1)
	_, err := Load(projectFixture(t, map[string]string{projectFile: other}))
	var help ui.HelpError
	if err == nil || !strings.Contains(err.Error(), "the project's org, acme, is not on this machine") ||
		!errors.As(err, &help) || !strings.Contains(help.Help, "`caspian org add acme` creates it") {
		t.Errorf("an org that is not on this machine: %v", err)
	}
	personal := strings.Replace(testProjectYAML, "  org: org1\n", "  org: personal\n", 1)
	if _, err := Load(projectFixture(t, map[string]string{projectFile: personal})); err != nil {
		t.Errorf("the personal org needs no folder yet: %v", err)
	}
}

// caspian.yaml must name the project's org, even with --org, which only has to agree; a different
// --org is refused.
func TestOrgIsRequired(t *testing.T) {
	noOrg := strings.Replace(testProjectYAML, "  org: org1\n", "", 1)
	opts := projectFixture(t, map[string]string{projectFile: noOrg})
	for _, selected := range []string{"", "org1"} {
		opts.Org = selected
		_, err := Load(opts)
		var help ui.HelpError
		if err == nil || !strings.Contains(err.Error(), "project needs org") || !errors.As(err, &help) ||
			!strings.Contains(help.Help, "`org: personal`") {
			t.Errorf("--org %q: a project without org is refused, with what to write: %v", selected, err)
		}
	}
	opts = projectFixture(t, nil)
	opts.Org = "org1"
	if got := loadInstance(t, opts, "").Config.Org; got != "org1" {
		t.Errorf("an --org that agrees: %q", got)
	}
	opts.Org = "other"
	if _, err := Load(opts); err == nil || !strings.Contains(err.Error(), `belongs to org "org1"`) {
		t.Errorf("a different --org is refused: %v", err)
	}
}

func TestParseSize(t *testing.T) {
	for text, want := range map[string]int64{"512MB": 512 << 20, "4GB": 4 << 30, "1TB": 1 << 40} {
		if got, err := ParseSize(text); err != nil || got != want {
			t.Errorf("%s: %d %v", text, got, err)
		}
	}
	for _, text := range []string{"4G", "0GB", "1.5GB", "-1GB", "GB"} {
		if _, err := ParseSize(text); err == nil {
			t.Errorf("%s: want an error", text)
		}
	}
}

// An entry's http without headers gets Authorization, and a later layer
// removes from the module's headers.
func TestHeaders(t *testing.T) {
	opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
services:
  gitlab:
    http:
      headers_remove: [Authorization]
  api:
    http:
      hosts: [api.example]
      token: $secret.api_token
      allow: ["GET /status"]
    network:
      allow: [api.example]
`})
	headers := map[string]string{}
	for _, s := range loadInstance(t, opts, "").Config.Services {
		headers[s.Name] = strings.Join(s.Headers, ",")
	}
	if headers["gitlab"] != "PRIVATE-TOKEN" || headers["api"] != "Authorization" {
		t.Errorf("headers: %v", headers)
	}
}

// Names for machines merge key by key within an entry: a later file adds
// names and replaces an address; config show prints them.
func TestHostsMergeKeyByKey(t *testing.T) {
	opts := projectFixture(t, map[string]string{
		orgFile: testOrgYAML + `  lan:
    network:
      hosts:
        testbox: 192.168.1.22
        testbox.local: 192.168.1.22
        board_a1: 10.20.0.11
`,
		projectFile: testProjectYAML + `
services:
  lan:
    network:
      hosts:
        board_a1: 10.20.0.99
`})
	m := loadInstance(t, opts, "")
	var got []string
	for _, h := range m.Config.Hosts {
		got = append(got, h.Name+"="+h.Address.String())
	}
	sameStrings(t, "hosts", got, "testbox=192.168.1.22", "testbox.local=192.168.1.22", "board_a1=10.20.0.99")
	var out bytes.Buffer
	if err := m.Show(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "testbox.local: 192.168.1.22") ||
		!strings.Contains(out.String(), "board_a1: 10.20.0.99") {
		t.Errorf("config show does not print the names:\n%s", out.String())
	}
}

// Variables only warn: about a secret's value, which then enters the VM, and
// about a placeholder that no service replaces.
func TestEnvWarnings(t *testing.T) {
	for name, tc := range map[string]struct{ env, want string }{
		"a service's placeholder": {"T: $secret.gitlab_token.placeholder", ""},
		"a placeholder that no service replaces": {"U: $secret.u.placeholder",
			"env: U holds $secret.u.placeholder, but no service has the token $secret.u"},
		"a secret's value": {"T: $secret.gitlab_token",
			"env: T refers to a secret, whose value would then enter the VM"},
	} {
		opts := projectFixture(t, map[string]string{projectFile: testProjectYAML +
			"services:\n  editor:\n    env:\n      " + tc.env + "\n"})
		got := strings.Join(loadInstance(t, opts, "").Warnings, "\n")
		if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
			t.Errorf("%s: warnings %q, want %q", name, got, tc.want)
		}
	}
}

// The tools come from the entries, with their options, in the order of the
// entries.
func TestTools(t *testing.T) {
	opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
services:
  claude-code:
    from: module.tools.claude-code
    tools:
      claude-code:
        version: "2.1.300"
  basic:
    from: module.developer.basic
`})
	m := loadInstance(t, opts, "")
	want := []tools.Tool{{Name: "claude-code", Version: "2.1.300"}, {Name: "developer-basic"}}
	if !slices.Equal(m.Config.Tools, want) {
		t.Errorf("tools: %v", m.Config.Tools)
	}
}

// System.timezone refuses what is not an IANA time zone.
func TestTimezoneRefusals(t *testing.T) {
	for _, bad := range []string{"Mars/Olympus", "Local", "../UTC", "Europe/Lisbon;id"} {
		err := loadError(t, map[string]string{projectFile: testProjectYAML + "system:\n  timezone: \"" + bad + "\"\n"})
		if !strings.Contains(err, "caspian.yaml") {
			t.Errorf("%s: %s", bad, err)
		}
	}
}

// mountFixture writes the project p1 with one mount and the folders of
// Caspian under the test's home, and returns the options to load it.
func mountFixture(t *testing.T, mount, extra string) Options {
	t.Helper()
	opts := projectFixture(t, nil)
	for name, dir := range map[string]string{"XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache",
		"XDG_RUNTIME_DIR": "run"} {
		t.Setenv(name, filepath.Join(opts.Home.User, dir))
	}
	writeFiles(t, opts.Home.User, map[string]string{projectFile: testProjectYAML + extra +
		"mounts:\n  folders: [\"" + mount + "\"]\n"})
	return opts
}

// A folder is mounted before the folders inside it, whatever the order they
// are written in: mounted after them, it would hide them.
func TestMountsComeBeforeTheFoldersInsideThem(t *testing.T) {
	opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
mounts:
  folders: [./docs:/work/docs/, ./work:/work, ./other:/other, ./deep:/work/docs/deep]
`})
	var guests []string
	for _, m := range loadInstance(t, opts, "").Config.Mounts {
		guests = append(guests, m.Guest)
	}
	sameStrings(t, "mount order", guests, "/work", "/other", "/work/docs/", "/work/docs/deep")
}

func TestMountsNeverShareCaspiansOwnFolders(t *testing.T) {
	for mount, refused := range map[string]bool{
		"$cache/downloads:/cache/downloads": false,
		"$project_cache:/cache/project":     false,
		"/srv/data:/data":                   false,
		"$cache:/c":                         true, // the org's build cache
		"$state:/s":                         true,
		"$project_state:/s":                 true,
		"~:/home-of-the-user":               true, // holds ~/.caspian
		"~/.caspian/orgs/org1:/org":         true,
	} {
		_, err := Load(mountFixture(t, mount, ""))
		if got := err != nil && strings.Contains(err.Error(), "would share"); got != refused {
			t.Errorf("%s: refused=%v, want %v (%v)", mount, got, refused, err)
		}
	}
}

// A folder inside the setup repository may be shared, but not the repository
// as a whole, a folder holding it, its .git (whose settings Git on the host
// obeys), the image's folder or a secrets folder, wherever that is.
func TestMountsInsideTheSetupRepository(t *testing.T) {
	secrets := "secrets:\n  include: [./secrets, ~/team-secrets]\n"
	for mount, want := range map[string]string{
		"./work:/work":            "",
		"./release/v1:/release":   "",
		"../other:/other":         "",
		"./:/setup":               "the setup repository, whose configuration files",
		".:/setup":                "the setup repository, whose configuration files",
		"../:/projects":           "the setup repository, whose configuration files", // holds it
		"./.git:/git":             "the setup repository's .git",
		"./.git/hooks:/hooks":     "the setup repository's .git",
		"./caspian:/caspian":      "the setup repository's caspian folder",
		"./caspian/shared:/s":     "the setup repository's caspian folder",
		"./image:/image":          "the image's folder",
		"./image/files:/files":    "the image's folder",
		"./secrets:/secrets":      "the secrets folder ~/src/p1/secrets",
		"./secrets/old:/s":        "the secrets folder",
		"~/team-secrets:/secrets": "the secrets folder ~/team-secrets",
	} {
		m, err := Load(mountFixture(t, mount, secrets))
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v", mount, err)
		case want == "" && len(m.Warnings) > 0:
			t.Errorf("%s: no warning, got %v", mount, m.Warnings)
		case want != "" && (err == nil || !strings.Contains(err.Error(), "would share "+want)):
			t.Errorf("%s: want it refused with %q, got %v", mount, want, err)
		}
	}
	// With the Containerfile at the top, the whole setup repository is the
	// image's folder: nothing in it may be shared, and the error says where
	// the Containerfile goes instead.
	top := strings.Replace(testProjectYAML, "./image/Containerfile", "./Containerfile", 1)
	opts := projectFixture(t, map[string]string{projectFile: top + "mounts:\n  folders: [./work:/work]\n"})
	if _, err := Load(opts); err == nil || !strings.Contains(err.Error(), "would share the image's folder") ||
		!strings.Contains(err.Error(), "./caspian/image") {
		t.Errorf("a mount in the folder of a Containerfile at the top: %v", err)
	}
}

// No mount may share a file that the configuration includes or a modules
// folder, inside the setup repository or elsewhere: the VM could write the
// configuration of its next start, such as a mount of the home or a module
// that sends a token to any host.
func TestMountsNeverShareTheConfiguration(t *testing.T) {
	extra := "include: [./config/extra.yaml, ~/shared/team.yaml]\nmodules:\n  include: [./modules]\n"
	for mount, want := range map[string]string{
		"./work:/work":         "",
		"./config:/config":     "the configuration file ~/src/p1/config/extra.yaml",
		"~/shared:/shared":     "the configuration file ~/shared/team.yaml",
		"./modules:/modules":   "the modules folder ~/src/p1/modules",
		"./modules/old:/old":   "the modules folder ~/src/p1/modules",
		"~/src/p1/config:/cfg": "the configuration file ~/src/p1/config/extra.yaml",
	} {
		opts := mountFixture(t, mount, extra)
		writeFiles(t, opts.Home.User, map[string]string{
			"src/p1/config/extra.yaml": "resources:\n  cpu: 3\n",
			"shared/team.yaml":         "resources:\n  memory: 2GB\n",
			"src/p1/modules/m.yaml":    "modules:\n  m:\n    config:\n      network:\n        allow: [m.example]\n",
		})
		_, err := Load(opts)
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v", mount, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), "would share "+want)):
			t.Errorf("%s: want it refused with %q, got %v", mount, want, err)
		}
	}
}

// testHome returns a new, empty home with its ~/.caspian.
func testHome(t *testing.T) state.Home {
	t.Helper()
	user := t.TempDir()
	return state.Home{User: user, Dir: filepath.Join(user, ".caspian")}
}

// `caspian setup` writes the developer's name and email into host.yaml as
// written, whatever characters they have, beside what the file holds, one at
// a time too; a text that cannot be an author changes nothing.
func TestSetUser(t *testing.T) {
	home := testHome(t)
	if err := SetUser(home, User{Name: "Jane\nDoe"}); err == nil ||
		!strings.Contains(err.Error(), "the name has a control character") {
		t.Errorf("a name with a line break: %v", err)
	}
	if _, err := os.Stat(home.HostFile()); err == nil {
		t.Error("a refused name writes no host.yaml")
	}
	// A new host.yaml is the template's, with the user section added; the
	// limit is added to it later.
	want := User{Name: `Jane "JD" Doe: #1`}
	if err := SetUser(home, want); err != nil {
		t.Fatal(err)
	}
	if got, err := HostUser(home); err != nil || got != want {
		t.Errorf("after the name: %+v, %v; want %+v", got, err, want)
	}
	if err := SetMemoryLimit(home, "8GB"); err != nil {
		t.Fatal(err)
	}
	want.Email = "jane@organization1.example"
	if err := SetUser(home, User{Email: want.Email}); err != nil {
		t.Fatal(err)
	}
	got, err := HostUser(home)
	if limit, _ := HostMemoryLimit(home); err != nil || got != want || limit != 8<<30 {
		t.Errorf("after the limit and the email: %+v, %v, limit %d; want %+v", got, err, limit, want)
	}
	data, _ := os.ReadFile(home.HostFile())
	if text := string(data); strings.Count(text, "\nuser:\n") != 1 || !strings.Contains(text, "# Generated with") ||
		!strings.Contains(text, "# Your name and email, which Git in the VMs commits with.") {
		t.Errorf("host.yaml has one user section, below its comment, in the template's file:\n%s", text)
	}
	// A host.yaml written by hand, with its own indent, gets both.
	home = testHome(t)
	writeFiles(t, home.User, map[string]string{".caspian/host.yaml": "limits:\n    memory: 4GB\n"})
	want = User{Name: "Jane Doe", Email: "jane@organization1.example"}
	if err := SetUser(home, want); err != nil {
		t.Fatal(err)
	}
	if got, err := HostUser(home); err != nil || got != want {
		t.Errorf("in a file written by hand: %+v, %v; want %+v", got, err, want)
	}
}

func TestOrgsAndInit(t *testing.T) {
	home := testHome(t)
	if err := AddOrg(home, "organization1"); err != nil {
		t.Fatal(err)
	}
	if err := AddOrg(home, "organization1"); err == nil {
		t.Error("an existing org is refused")
	}
	if err := AddOrg(home, "Not Valid"); err == nil {
		t.Error("an invalid name is refused")
	}
	if info, err := os.Stat(home.OrgSecrets("organization1")); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("secrets folder: %v %v", info, err)
	}
	if info, err := os.Stat(filepath.Join(home.Org("organization1"), "modules")); err != nil || !info.IsDir() {
		t.Errorf("modules folder: %v", err)
	}
	repo := filepath.Join(home.User, "src", "project1-caspian")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	written, err := Init(home, repo, "organization1")
	if err != nil || len(written) != 4 {
		t.Fatalf("init: %v %v", written, err)
	}
	if written[0] != filepath.Join(repo, "caspian.yaml") ||
		written[1] != filepath.Join(repo, "caspian", "image", "Containerfile") ||
		written[2] != filepath.Join(repo, "caspian", "AGENTS.md") || written[3] != filepath.Join(repo, ".gitignore") {
		t.Errorf("init writes caspian.yaml and .gitignore at the top, and the other files in the caspian folder, "+
			"the Containerfile in a folder of its own: %v", written)
	}
	orgYAML := filepath.Join(home.Org("organization1"), "org.yaml")
	// Every file says which Caspian wrote it; a configuration file names its
	// schema first.
	for _, path := range append(slices.Clone(written), orgYAML, filepath.Join(home.Org("organization1"), "AGENTS.md")) {
		data, _ := os.ReadFile(path)
		lines := strings.SplitN(string(data), "\n", 3)
		if !strings.Contains(lines[0]+lines[1], "Generated with caspian") {
			t.Errorf("%s does not start with the generated line", path)
		}
		if strings.HasSuffix(path, ".yaml") && !strings.HasPrefix(lines[0], "# yaml-language-server: $schema=") {
			t.Errorf("%s does not name its schema first: %q", path, lines[0])
		}
		if !strings.HasSuffix(path, "Containerfile") {
			continue
		}
		// Docker reads a # after an instruction as part of it.
		for _, line := range strings.Split(string(data), "\n") {
			if !strings.HasPrefix(line, "#") && strings.Contains(line, "#") {
				t.Errorf("%s: a comment after text: %q", path, line)
			}
		}
	}
	for _, path := range []string{written[0], orgYAML} {
		data, _ := os.ReadFile(path)
		if _, err := readYAML(data, filepath.Base(path)); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	// The new project is valid, as `caspian config check` sees it.
	m, err := Load(Options{Dir: repo, Home: home})
	if err != nil {
		t.Fatalf("the caspian.yaml that init writes must load: %v", err)
	}
	c := m.Config
	if c.Project.Name != "project1" || c.Org != "organization1" || c.Project.Containerfile != written[1] {
		t.Errorf("config: %+v", c)
	}
	sameStrings(t, "instructions", c.Instructions, filepath.Join(home.Org("organization1"), "AGENTS.md"),
		filepath.Join(repo, "caspian", "AGENTS.md"))
	sameStrings(t, "secrets folders", c.SecretFolders, home.OrgSecrets("organization1"))
	if !slices.Equal(c.Tools, []tools.Tool{{Name: "developer-basic"}}) {
		t.Errorf("init selects developer-basic: %v", c.Tools)
	}
	text, _ := os.ReadFile(written[0])
	for _, want := range []string{"  #~ claude-code: {from: module.tools.claude-code}\n",
		"  #~ anthropic: {from: module.anthropic.subscription}",
		"  #~ gitlab: {from: module.gitlab.api, with: {lfs: false}}",
		"#~ system:  # Settings of the VM's operating system"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("init's caspian.yaml shows %q:\n%s", want, text)
		}
	}
	gitignore, _ := os.ReadFile(written[3])
	for _, want := range []string{"\ncaspian.local.yaml\n", "\ncaspian/.caspian.schema.json\n"} {
		if !strings.Contains(string(gitignore), want) {
			t.Errorf(".gitignore lists %q:\n%s", want, gitignore)
		}
	}
	if _, err := Init(home, repo, "organization1"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("init never replaces files: %v", err)
	}
	// Without --org the project is personal, and the personal org is created.
	other := filepath.Join(home.User, "src", "project2")
	writeFiles(t, home.User, map[string]string{"src/project2/caspian/AGENTS.md": "# Mine\n"})
	if written, err := Init(home, other, ""); err != nil || len(written) != 3 {
		t.Fatal(written, err)
	}
	if data, _ := os.ReadFile(filepath.Join(other, "caspian", "AGENTS.md")); string(data) != "# Mine\n" {
		t.Errorf("init kept the existing AGENTS.md: %q", data)
	}
	if _, err := Load(Options{Dir: other, Home: home}); err != nil {
		t.Errorf("a personal project loads: %v", err)
	}
	orgs, err := Orgs(home)
	if err != nil || strings.Join(orgs, " ") != "organization1 personal" {
		t.Errorf("orgs: %v %v", orgs, err)
	}
	if _, err := Init(home, filepath.Join(home.User, "src"), "missing"); err == nil {
		t.Error("an org that does not exist is refused")
	}
}

// A link where init writes a file is a file that exists, even when it leads
// nowhere: init never writes through it, as a cloned folder could hold one.
func TestInitNeverWritesThroughALink(t *testing.T) {
	home := testHome(t)
	repo := filepath.Join(home.User, "src", "project1")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home.User, "elsewhere")
	if err := os.Symlink(target, filepath.Join(repo, ".gitignore")); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(home, repo, ""); err == nil || !strings.Contains(err.Error(), ".gitignore already exists") {
		t.Errorf("a link at .gitignore: %v", err)
	}
	if _, err := os.Lstat(target); err == nil {
		t.Error("init wrote through the link")
	}
}

func TestSetMemoryLimit(t *testing.T) {
	home := testHome(t)
	if err := SetMemoryLimit(home, "8GB"); err != nil {
		t.Fatal(err)
	}
	if limit, err := HostMemoryLimit(home); err != nil || limit != 8<<30 {
		t.Errorf("a new host.yaml: %d %v", limit, err)
	}
	if data, _ := os.ReadFile(home.HostFile()); !strings.HasPrefix(string(data),
		"# yaml-language-server: $schema=schema/caspian.schema.json\n# Generated with") {
		t.Errorf("a new host.yaml names its schema and Caspian:\n%s", data)
	}
	if err := SetMemoryLimit(home, "lots"); err == nil {
		t.Error("a size that does not parse is refused")
	}
	for name, content := range map[string]string{
		"a limits section":               "paths:\n  state: /data/state\n\nlimits:\n  cpu: 16\n",
		"a comment after the header":     "limits:   # this machine\n    cpu: 16\n",
		"a comment first in the section": "limits:\n  # this machine\n  cpu: 16\n",
		"no limits section":              "paths:\n  state: /data\n",
		"no newline at the end":          "paths:\n  state: /data",
	} {
		home := testHome(t)
		writeFiles(t, home.User, map[string]string{".caspian/host.yaml": content})
		if err := SetMemoryLimit(home, "12GB"); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		data, _ := os.ReadFile(home.HostFile())
		if limit, err := HostMemoryLimit(home); err != nil || limit != 12<<30 ||
			!strings.HasPrefix(string(data), strings.TrimSuffix(content, "\n")) && !strings.Contains(string(data), "cpu: 16") {
			t.Errorf("%s: %d %v\n%s", name, limit, err, data)
		}
	}
	// limits on one line cannot take a line below it: an error, and the file
	// stays as it was.
	home = testHome(t)
	inline := "limits: {cpu: 16}\n"
	writeFiles(t, home.User, map[string]string{".caspian/host.yaml": inline})
	if err := SetMemoryLimit(home, "8GB"); err == nil || !strings.Contains(err.Error(), "under limits yourself") {
		t.Errorf("limits on one line: %v", err)
	}
	if data, _ := os.ReadFile(home.HostFile()); string(data) != inline {
		t.Errorf("host.yaml is left as it was: %q", data)
	}
}

// host.yaml's paths are relative to ~/.caspian, and the defaults fill in the
// rest.
func TestHostPaths(t *testing.T) {
	home := testHome(t)
	writeFiles(t, home.User, map[string]string{".caspian/host.yaml": "paths:\n  state: ./state\n  run: ~/run\n"})
	paths, err := HostPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	defaults := state.DefaultPaths(home)
	if paths.State != filepath.Join(home.Dir, "state") || paths.Run != filepath.Join(home.User, "run") ||
		paths.Cache != defaults.Cache {
		t.Errorf("paths: %+v", paths)
	}
}

// The files that `caspian init`, `caspian org add` and `caspian setup` write have comments above
// their sections only, and name every built-in module, as a #~ example or, for a module that is
// the other choice of an entry, in the section's comment; each example, uncommented as a
// developer does it, loads. The templates are static, so a module or a key that changes must
// change them too. Each example is uncommented alone.
func TestTemplateExamples(t *testing.T) {
	home := testHome(t)
	if err := AddOrg(home, "organization1"); err != nil {
		t.Fatal(err)
	}
	if err := SetMemoryLimit(home, "8GB"); err != nil {
		t.Fatal(err)
	}
	repos := map[string]string{} // the setup repository of each caspian.yaml
	for _, org := range []string{"", "organization1"} {
		repo := filepath.Join(home.User, "project-"+cmp.Or(org, "personal"))
		writeFiles(t, repo, map[string]string{".keep": ""})
		if _, err := Init(home, repo, org); err != nil {
			t.Fatal(err)
		}
		repos[filepath.Join(repo, "caspian.yaml")] = repo
	}
	merged, err := Load(Options{Dir: repos[filepath.Join(home.User, "project-personal", "caspian.yaml")], Home: home})
	if err != nil {
		t.Fatal(err)
	}
	orgYAML := filepath.Join(home.Org("organization1"), "org.yaml")
	for _, path := range []string{orgYAML, filepath.Join(home.User, "project-personal", "caspian.yaml")} {
		data, _ := os.ReadFile(path)
		for _, name := range merged.ModuleNames() {
			if !strings.Contains(string(data), "from: "+name) {
				t.Errorf("%s has no example of the module %s", path, name)
			}
		}
	}
	// load reads a file of the three kinds with its new text, as Caspian does.
	load := func(path, text string) error {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		switch {
		case path == home.HostFile():
			_, err := HostPaths(home)
			return err
		case path == orgYAML:
			_, err := Load(Options{Dir: repos[filepath.Join(home.User, "project-organization1", "caspian.yaml")],
				Home: home})
			return err
		}
		_, err := LoadAll(Options{Dir: repos[path], Home: home})
		return err
	}
	examples := 0
	for _, path := range []string{home.HostFile(), orgYAML, filepath.Join(home.User, "project-personal", "caspian.yaml"),
		filepath.Join(home.User, "project-organization1", "caspian.yaml")} {
		data, _ := os.ReadFile(path)
		// Comments go above each section; inside one, only #~ examples.
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, " ") && strings.HasPrefix(strings.TrimLeft(line, " "), "# ") {
				t.Errorf("%s: a comment inside a section: %q", path, line)
			}
		}
		for _, changed := range uncommentEach(string(data)) {
			examples++
			if err := load(path, changed); err != nil {
				t.Errorf("%s: an example does not load: %v\n%s", path, err, changed)
			}
		}
		if err := load(path, string(data)); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	if examples < 20 {
		t.Errorf("only %d examples uncommented", examples)
	}
}

// uncommentEach returns a file's text once for each of its examples, with that example
// uncommented as a developer does it: "#~ " goes from its first line and from the example lines
// indented deeper under it, but for a list of modules, of which only the first goes. A line
// under another example's first line is part of that example.
func uncommentEach(text string) []string {
	lines := strings.Split(text, "\n")
	uncomment := func(line string) string {
		rest := strings.TrimLeft(line, " ")
		return line[:len(line)-len(rest)] + strings.TrimPrefix(rest, "#~ ")
	}
	var out []string
	head := -1 // the indent of the example that the lines below belong to, or -1
	for i, line := range lines {
		rest := strings.TrimLeft(line, " ")
		indent := len(line) - len(rest)
		switch {
		case !strings.HasPrefix(rest, "#"):
			head = -1
			continue
		case !strings.HasPrefix(rest, "#~ "), head >= 0 && indent > head:
			continue // a comment, or a line of the example above
		}
		head = indent
		changed := slices.Clone(lines)
		changed[i] = uncomment(line)
		for j := i + 1; j < len(lines); j++ {
			next := strings.TrimLeft(lines[j], " ")
			if len(lines[j])-len(next) <= indent || !strings.HasPrefix(next, "#") {
				break
			}
			if strings.HasPrefix(next, "#~ ") {
				changed[j] = uncomment(lines[j])
				if strings.Contains(next, "{from: module.") {
					break // a module: one of them, as a developer picks one
				}
			}
		}
		out = append(out, strings.Join(changed, "\n"))
	}
	return out
}
