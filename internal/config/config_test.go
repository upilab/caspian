// Tests of the YAML configuration: the YAML rules, the layers, the entries and modules, the
// refusals and warnings, and the example of testdata/yaml_example.
//
// These tests need no VM. The built-in defaults.yaml and modules are the real ones; a test's own
// modules are in its org's modules folder.

package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"caspian/internal/state"
)

// The files of the tests' org and project, which a test changes or adds to.
const (
	// testUserYAML is the author that the tests' org gives Git, so that its
	// Git service warns about none.
	testUserYAML = "user:\n  name: Test Developer\n  email: test@example.invalid\n"
	// testOrgNoUserYAML is the org's file without an author.
	testOrgNoUserYAML = `modules:
  include: [./modules]
services:
  gitlab:
    from: module.gitlab.api
    with:
      host: git.example
`
	testOrgYAML     = testUserYAML + testOrgNoUserYAML
	testModulesYAML = `modules:
  tools.a:
    config:
      tools: {codex: true}
      network:
        allow: [github.com, a.example]
  tools.b:
    config:
      tools: {opencode: true}
      network:
        allow: [github.com, b.example]
`
	testProjectYAML = `project:
  org: org1
  name: p1
  image: "p1:1"
  containerfile: ./image/Containerfile
`
	orgFile     = ".caspian/orgs/org1/org.yaml"
	projectFile = "src/p1/caspian.yaml"
)

// projectFixture writes a home with the org org1 and the project p1, then the
// test's own files, which replace or add to them, and returns the options to
// load the project.
func projectFixture(t *testing.T, files map[string]string) Options {
	t.Helper()
	for _, name := range []string{"XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(name, "")
	}
	user := t.TempDir()
	all := map[string]string{
		orgFile:                                testOrgYAML,
		".caspian/orgs/org1/modules/test.yaml": testModulesYAML,
		projectFile:                            testProjectYAML,
	}
	for name, content := range files {
		all[name] = content
	}
	writeFiles(t, user, all)
	return Options{Dir: filepath.Join(user, "src/p1"), Home: state.Home{User: user, Dir: filepath.Join(user, ".caspian")}}
}

// loadInstance loads an instance and fails the test on an error.
func loadInstance(t *testing.T, opts Options, instance string) *Merged {
	t.Helper()
	opts.Instance = instance
	m, err := Load(opts)
	if err != nil {
		t.Fatalf("instance %q: %v", instance, err)
	}
	return m
}

// entryOf returns an entry's built values, or nil when the instance does not
// have the entry.
func entryOf(m *Merged, name string) *table {
	for _, e := range m.result.entries {
		if e.name == name && e.off == "" {
			return e.built
		}
	}
	return nil
}

// allowRules returns every rule of the built entries: what the VM may reach.
func allowRules(m *Merged) []string { return m.Config.NetworkAllow }

// sameStrings fails the test when a list differs from what is wanted.
func sameStrings(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// An instance changes one parameter: everything the module derives from it
// follows, and a change that another layer made to the entry stays.
func TestParameterChangeFollowsEverywhere(t *testing.T) {
	opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
services:
  gitlab:
    http:
      headers_remove: [PRIVATE-TOKEN]
instances:
  owner:
    services:
      gitlab:
        with:
          secret: gitlab_personal
`})
	owner := entryOf(loadInstance(t, opts, "owner"), "gitlab")
	for path, want := range map[string]string{
		"http.token":       "$secret.gitlab_personal",
		"git.placeholder":  "$secret.gitlab_personal.placeholder",
		"env.GITLAB_TOKEN": "$secret.gitlab_personal.placeholder",
	} {
		if got := owner.stringAt(strings.Split(path, ".")...); got != want {
			t.Errorf("owner's %s = %s, want %s", path, got, want)
		}
	}
	sameStrings(t, "owner's headers", owner.stringsAt("http", "headers"), "Authorization")
	main := loadInstance(t, opts, "main")
	if got := entryOf(main, "gitlab").stringAt("http", "token"); got != "$secret.gitlab_token" {
		t.Errorf("main's token = %s", got)
	}
	if len(main.Config.Services) != 1 || main.Config.Services[0].Git == nil {
		t.Errorf("main's services: %+v", main.Config.Services)
	}
}

// Conditions use the final parameters, in module order, before the entry's own settings.
func TestModuleConditions(t *testing.T) {
	opts := projectFixture(t, map[string]string{
		".caspian/orgs/org1/modules/demo.yaml": `modules:
  demo:
    params:
      extra: {type: boolean, default: true}
      other: {type: boolean, default: false}
      host: {type: string, default: extra.example}
    config:
      network: {allow: [base.example]}
    when:
      other:
        network: {allow: [other.example]}
        env: {MODE: other}
      extra:
        network: {allow: ["{{.host}}"]}
        env: {MODE: extra}
`,
		projectFile: testProjectYAML + `
services:
  demo:
    from: module.demo
    with: {other: true, host: custom.example}
    network: {allow: [last.example]}
`,
	})
	demo := entryOf(loadInstance(t, opts, "main"), "demo")
	sameStrings(t, "conditional rules", demo.stringsAt("network", "allow"),
		"base.example", "other.example", "custom.example", "last.example")
	if got := demo.stringAt("env", "MODE"); got != "extra" {
		t.Errorf("MODE = %q, want extra", got)
	}
}

// A file removes an item that a module generates: in the file that names the
// module, in a later file, and in an earlier one.
func TestRemoveFromModuleOutputInAnyLayer(t *testing.T) {
	cases := map[string]map[string]string{
		"same file": {projectFile: testProjectYAML + `
services:
  tool-a:
    from: module.tools.a
    network:
      allow_remove: [github.com]
`},
		"later file": {projectFile: testProjectYAML + `
services:
  tool-a:
    from: module.tools.a
`, "src/p1/caspian.b.yaml": `
services:
  tool-a:
    network:
      allow_remove: [github.com]
`},
		"earlier file": {orgFile: testOrgYAML + `
  tool-a:
    network:
      allow_remove: [github.com]
`, projectFile: testProjectYAML + `
services:
  tool-a:
    from: module.tools.a
`},
	}
	for name, files := range cases {
		m := loadInstance(t, projectFixture(t, files), "main")
		sameStrings(t, name+": allow", entryOf(m, "tool-a").stringsAt("network", "allow"), "a.example")
		if len(m.Warnings) > 0 {
			t.Errorf("%s: warnings %v", name, m.Warnings)
		}
	}
}

// <list>_clear empties what the module generates, and the same file fills
// the list again.
func TestClearThenFill(t *testing.T) {
	opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
services:
  tool-a:
    from: module.tools.a
    network:
      allow_clear: true
      allow: [mirror.example]
`})
	sameStrings(t, "allow", entryOf(loadInstance(t, opts, "main"), "tool-a").stringsAt("network", "allow"),
		"mirror.example")
}

// An instance turns an entry off: nothing of it is left there, and the other
// instances keep it.
func TestOffLeavesNoTrace(t *testing.T) {
	opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
instances:
  owner:
    services:
      gitlab: false
`})
	owner := loadInstance(t, opts, "owner")
	if entryOf(owner, "gitlab") != nil || len(owner.Config.Services) != 0 {
		t.Error("owner still has the entry gitlab")
	}
	if slices.Contains(allowRules(owner), "git.example") {
		t.Error("owner may still reach git.example")
	}
	if !slices.Contains(allowRules(loadInstance(t, opts, "main")), "git.example") {
		t.Error("main lost the entry gitlab")
	}
}

// An entry that is turned off and defined again in a later file starts from
// nothing: what the org wrote for the first one does not apply to it.
func TestOffThenDefinedAgainIsFresh(t *testing.T) {
	opts := projectFixture(t, map[string]string{
		orgFile: testOrgYAML + `    network:
      allow: [extra.example]
      allow_remove: [new.example]
`,
		projectFile: testProjectYAML + `
services:
  gitlab: false
`,
		"src/p1/caspian.b.yaml": `
services:
  gitlab:
    from: module.gitlab.api
    with:
      host: new.example
`})
	gitlab := entryOf(loadInstance(t, opts, "main"), "gitlab")
	sameStrings(t, "allow", gitlab.stringsAt("network", "allow"), "new.example")
	sameStrings(t, "hosts", gitlab.stringsAt("http", "hosts"), "new.example")
}

// Two entries allow the same host. Turning one off keeps the host for the other.
func TestSameHostInTwoEntries(t *testing.T) {
	opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
services:
  tool-a:
    from: module.tools.a
  tool-b:
    from: module.tools.b
instances:
  owner:
    services:
      tool-a: false
`})
	main := allowRules(loadInstance(t, opts, "main"))
	if n := len(slices.DeleteFunc(slices.Clone(main), func(r string) bool { return r != "github.com" })); n != 2 {
		t.Errorf("main has github.com %d times, want one rule in each entry", n)
	}
	owner := allowRules(loadInstance(t, opts, "owner"))
	if !slices.Contains(owner, "github.com") || slices.Contains(owner, "a.example") {
		t.Errorf("owner's rules = %v, want github.com from tool-b and nothing of tool-a", owner)
	}
}

// A service's host needs an allow rule too. Without one Caspian warns; a
// wildcard rule of any entry is enough.
func TestWarnWhenServiceHostIsNotAllowed(t *testing.T) {
	opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
services:
  gitlab:
    network:
      allow_remove: [git.example]
`})
	m := loadInstance(t, opts, "main")
	if len(m.Warnings) != 1 || !strings.Contains(m.Warnings[0], "no network.allow rule lets the VM reach git.example") {
		t.Errorf("warnings = %v", m.Warnings)
	}
	opts = projectFixture(t, map[string]string{projectFile: testProjectYAML + `
services:
  gitlab:
    with:
      host: git.corp.example
    network:
      allow_remove: [git.corp.example]
  company:
    network:
      allow: ["*.corp.example"]
`})
	if m := loadInstance(t, opts, "main"); len(m.Warnings) != 0 {
		t.Errorf("warnings = %v", m.Warnings)
	}
}

// Every declared instance builds; main always exists; an instance that no
// file declares is refused, and InstanceNames lists the declared ones.
func TestInstances(t *testing.T) {
	opts := projectFixture(t, map[string]string{
		projectFile:                 testProjectYAML + "instances:\n  owner:\n    resources:\n      cpu: 2\n",
		"src/p1/caspian.other.yaml": "instances:\n  second:\n",
		"src/p1/caspian.local.yaml": "instances:\n  owner: {}\n  main:\n    resources:\n      cpu: 3\n",
	})
	for _, instance := range []string{"", "main", "owner", "second"} {
		loadInstance(t, opts, instance)
	}
	if got := loadInstance(t, opts, "main").Config.Resources.CPU; got != 3 {
		t.Errorf("main's cpu = %d", got)
	}
	if got := loadInstance(t, opts, "").Config.Resources.CPU; got != 2 {
		t.Errorf("the project's cpu = %d, want the default", got)
	}
	opts.Instance = "ownr"
	if _, err := Load(opts); err == nil || !strings.Contains(err.Error(), "has no instance ownr") {
		t.Errorf("a mistyped instance: %v", err)
	}
	names, err := InstanceNames(opts.Dir)
	if err != nil || !slices.Equal(names, []string{"owner", "second"}) {
		t.Errorf("instance names = %v, %v", names, err)
	}
}

// user.name and user.email come from any file, key by key, and an instance's
// section wins; a text that cannot be an author is refused.
func TestUser(t *testing.T) {
	opts := projectFixture(t, map[string]string{orgFile: testOrgNoUserYAML})
	if got := loadInstance(t, opts, "").Config.User; got != (User{}) {
		t.Errorf("unset user = %+v, want empty", got)
	}
	opts = projectFixture(t, map[string]string{
		orgFile: testOrgNoUserYAML + "user:\n  name: Jane Doe\n  email: jane@organization1.example\n",
		projectFile: testProjectYAML + "instances:\n  owner:\n    user:\n      email: jane.doe@example.org\n" +
			"  agent:\n    user:\n",
	})
	org := User{Name: "Jane Doe", Email: "jane@organization1.example"}
	for instance, want := range map[string]User{
		"main": org, "agent": org, "owner": {Name: "Jane Doe", Email: "jane.doe@example.org"},
	} {
		if got := loadInstance(t, opts, instance).Config.User; got != want {
			t.Errorf("%s's user = %+v, want %+v", instance, got, want)
		}
	}
	// host.yaml's user is the layer after the defaults: every org on this
	// machine has it, and a file changes it key by key.
	const hostFile = ".caspian/host.yaml"
	host := "limits:\n  memory: 8GB\nuser:\n  name: Jane Host\n  email: jane@host.example\n"
	opts = projectFixture(t, map[string]string{hostFile: host, orgFile: testOrgNoUserYAML})
	m := loadInstance(t, opts, "")
	if want := (User{Name: "Jane Host", Email: "jane@host.example"}); m.Config.User != want {
		t.Errorf("host.yaml's user = %+v, want %+v", m.Config.User, want)
	}
	var shown bytes.Buffer
	if err := m.Show(&shown); err != nil {
		t.Fatal(err)
	}
	if text := shown.String(); !strings.Contains(text, "#   defaults.yaml (built in)\n#   host.yaml\n") ||
		!regexp.MustCompile(`name: Jane Host +# host\.yaml`).MatchString(text) {
		t.Errorf("config show lists host.yaml after the defaults and names it after the value:\n%s", text)
	}
	if !slices.Contains(m.Files(), opts.Home.HostFile()) || len(m.Warnings) != 0 {
		t.Errorf("host.yaml is one of the files, and Git has its author: %q, %q", m.Files(), m.Warnings)
	}
	opts = projectFixture(t, map[string]string{
		hostFile: host, orgFile: testOrgNoUserYAML + "user:\n  email: jane@organization1.example\n",
	})
	if got, want := loadInstance(t, opts, "").Config.User, (User{Name: "Jane Host",
		Email: "jane@organization1.example"}); got != want {
		t.Errorf("an org's email over host.yaml's user = %+v, want %+v", got, want)
	}
	// A host.yaml without user is no layer.
	opts = projectFixture(t, map[string]string{hostFile: "limits:\n  memory: 8GB\n"})
	if files := loadInstance(t, opts, "").Files(); slices.Contains(files, opts.Home.HostFile()) {
		t.Errorf("host.yaml without user is among the layers: %q", files)
	}
	opts = projectFixture(t, map[string]string{
		hostFile: "user:\n  name: \"Jane\\nDoe\"\n", orgFile: testOrgNoUserYAML,
	})
	if _, err := Load(opts); err == nil || !strings.Contains(err.Error(), "host.yaml: user.name has a control character") {
		t.Errorf("a name in host.yaml that cannot be an author: %v", err)
	}
	for content, want := range map[string]string{
		"user:\n  name: \"Jane\\nDoe\"\n":          "caspian.yaml: user.name has a control character",
		"user:\n  email: \"<jane@example.org>\"\n": "caspian.yaml: user.email has < or >",
		"user:\n  name: \"  \"\n":                  "caspian.yaml: user.name is empty",
		"user:\n  nickname: jd\n":                  "nickname",
		"user: Jane Doe\n":                         "user",
	} {
		opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + content})
		if _, err := Load(opts); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", content, err, want)
		}
	}
}

// An entry's git.user is the author for its service's repositories; a later
// layer and an instance's section change it key by key, as the rest of an
// entry, and a text that cannot be an author is refused.
func TestGitServiceUser(t *testing.T) {
	// The org's file ends inside its entry gitlab, and the project changes
	// that entry by its name.
	const entry = "services:\n  gitlab:\n"
	opts := projectFixture(t, map[string]string{
		orgFile: testOrgNoUserYAML + "    git:\n      user:\n        email: jane@gitlab.example\n" +
			"user:\n  name: Jane Doe\n",
		projectFile: testProjectYAML + "instances:\n  owner:\n    services:\n      gitlab:\n        git:\n" +
			"          user:\n            name: Jane at Work\n",
		"src/p1/caspian.local.yaml": "services:\n  other:\n    from: module.gitlab.api\n    with:\n" +
			"      host: other.example\n      variable: OTHER_TOKEN\n",
	})
	for instance, want := range map[string]User{
		"main": {Email: "jane@gitlab.example"}, "owner": {Name: "Jane at Work", Email: "jane@gitlab.example"},
	} {
		m := loadInstance(t, opts, instance)
		if m.Config.User != (User{Name: "Jane Doe"}) {
			t.Errorf("%s's user = %+v", instance, m.Config.User)
		}
		for _, s := range m.Config.Services {
			if s.Name == "gitlab" && s.Git.User != want {
				t.Errorf("%s: gitlab's git.user = %+v, want %+v", instance, s.Git.User, want)
			}
			if s.Name == "other" && s.Git.User != (User{}) {
				t.Errorf("%s: an entry without git.user has %+v", instance, s.Git.User)
			}
		}
	}
	for content, want := range map[string]string{
		"    git:\n      user:\n        email: \"a\\tb\"\n": "caspian.yaml: services.gitlab.git.user.email has a control",
		"    git:\n      user:\n        nickname: jd\n":     "nickname",
	} {
		opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + entry + content})
		if _, err := Load(opts); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", content, err, want)
		}
	}
}

// A Git service without an author warns, and names what is missing: what
// neither user nor the entry's git.user sets. A project without a Git
// service does not warn.
func TestWarnWhenGitHasNoAuthor(t *testing.T) {
	const gitUser = "    git:\n      user:\n"
	for name, tc := range map[string]struct{ org, want string }{
		"no author":                  {testOrgNoUserYAML, "or set user.name and user.email in ~/.caspian/host.yaml"},
		"a name only":                {testOrgNoUserYAML + "user:\n  name: Jane Doe\n", "or set user.email in"},
		"the entry's own email only": {testOrgNoUserYAML + gitUser + "        email: j@git.example\n", "or set user.name in"},
		"the entry's own author": {testOrgNoUserYAML + gitUser + "        name: Jane Doe\n" +
			"        email: j@git.example\n", ""},
		"user":           {testOrgYAML, ""},
		"no Git service": {"modules:\n  include: [./modules]\n", ""},
	} {
		m := loadInstance(t, projectFixture(t, map[string]string{orgFile: tc.org}), "main")
		var got []string
		for _, w := range m.Warnings {
			if strings.Contains(w, "no author") {
				got = append(got, w)
			}
		}
		switch {
		case tc.want == "" && len(got) > 0:
			t.Errorf("%s: no warning wanted, got %q", name, got)
		case tc.want != "" && (len(got) != 1 || !strings.Contains(got[0], tc.want)):
			t.Errorf("%s: warnings %q, want one with %q", name, got, tc.want)
		}
	}
}

// system.timezone comes from any file, an instance's section wins, and the
// key alone at the top of a file or an unknown time zone is refused.
func TestTimezone(t *testing.T) {
	opts := projectFixture(t, map[string]string{})
	if got := loadInstance(t, opts, "").Config.Timezone; got != "" {
		t.Errorf("unset timezone = %q, want empty", got)
	}
	opts = projectFixture(t, map[string]string{
		orgFile:     testOrgYAML + "system:\n  timezone: Europe/Lisbon\n",
		projectFile: testProjectYAML + "instances:\n  owner:\n    system:\n      timezone: Asia/Tokyo\n",
	})
	if got := loadInstance(t, opts, "main").Config.Timezone; got != "Europe/Lisbon" {
		t.Errorf("main's timezone = %q, want the org's", got)
	}
	if got := loadInstance(t, opts, "owner").Config.Timezone; got != "Asia/Tokyo" {
		t.Errorf("owner's timezone = %q, want its own", got)
	}
	for content, want := range map[string]string{
		"timezone: Europe/Lisbon\n": "caspian.yaml: line 6: there is no key timezone at the top of the file; " +
			"it goes under system",
		"system:\n  timezone: Europe/Lisbonn\n": "timezone \"Europe/Lisbonn\" is not a known IANA time zone",
	} {
		opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + content})
		if _, err := Load(opts); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", content, err, want)
		}
	}
}

// A key whose name the schema refuses is named in its own section, whatever
// the library checks after it: the library reuses the buffer that holds the
// location of such a problem (see sectionOf). The keys come in random order,
// so the check runs many times.
func TestRefusedKeyNameKeepsItsSection(t *testing.T) {
	data, err := readYAML([]byte(testProjectYAML+`services:
  x:
    tools:
      nothere: true
resources:
  cpu: 2
agents:
  instructions: [./a.md, ./b.md]
mounts:
  folders: [./a:/a]
`), "caspian.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for range 50 {
		err := validate(data)
		if err == nil || !strings.HasPrefix(err.Error(), `line 9: services.x.tools: "nothere" is not one of`) {
			t.Fatalf("got %v", err)
		}
	}
}

// What Caspian refuses, with the words the developer reads.
func TestRefusals(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"parameters for a mistyped entry", map[string]string{projectFile: testProjectYAML + `
services:
  gitlabb:
    with:
      secret: gitlab_personal
`}, "is the name mistyped?"},
		{"a parameter the module does not have", map[string]string{projectFile: testProjectYAML + `
services:
  gitlab:
    with:
      hostt: git.example
`}, "module.gitlab.api has no parameter hostt; its parameters: host, secret, username, variable, lfs"},
		{"quoted condition", map[string]string{projectFile: testProjectYAML + `
services:
  gitlab:
    with: {lfs: "false"}
`}, "module.gitlab.api needs true or false for lfs"},
		{"undeclared condition", map[string]string{".caspian/orgs/org1/modules/bad.yaml": `modules:
  bad:
    config: {env: {A: a}}
    when:
      typo: {env: {B: b}}
`}, "module.bad.when.typo needs a declared boolean parameter"},
		{"non-boolean condition", map[string]string{".caspian/orgs/org1/modules/bad.yaml": `modules:
  bad:
    params: {host: {type: string}}
    config: {env: {A: a}}
    when:
      host: {env: {B: b}}
`}, "module.bad.when.host needs a declared boolean parameter"},
		{"a module that does not exist", map[string]string{projectFile: testProjectYAML + `
services:
  x:
    from: module.nope
`}, "there is no module.nope"},
		{"a variable that two entries set", map[string]string{projectFile: testProjectYAML + `
services:
  second:
    from: module.gitlab.api
    with:
      host: second.example
`}, "services.gitlab and services.second both set the variable GITLAB_TOKEN"},
		{"a token that two entries use", map[string]string{projectFile: testProjectYAML + `
services:
  second:
    from: module.gitlab.api
    with:
      host: second.example
      secret: gitlab_token
      variable: SECOND_TOKEN
`}, "services.gitlab and services.second both set the token $secret.gitlab_token"},
		{"a port that two entries forward", map[string]string{projectFile: testProjectYAML + `
services:
  web:
    network:
      ports:
        8000: auto
  api:
    network:
      ports:
        8000: auto
`}, "services.web and services.api both set the port 8000"},
		{"a tool that two entries install", map[string]string{projectFile: testProjectYAML + `
services:
  one:
    from: module.tools.a
  two:
    from: module.tools.a
`}, "services.one and services.two both set the tool codex"},
		{"a name that two entries give, in two spellings", map[string]string{projectFile: testProjectYAML + `
services:
  lan:
    network:
      hosts:
        db.local: 10.0.0.1
  vpn:
    network:
      hosts:
        DB.local: 10.0.0.2
`}, "services.lan and services.vpn both set the name DB.local"},
		{"a fixed host port outside an instance", map[string]string{projectFile: testProjectYAML + `
services:
  web:
    network:
      ports:
        8000: 8000
`}, "caspian.yaml: line 11: services.web.network.ports.8000: value must be 'auto'"},
		{"a service without a token", map[string]string{projectFile: testProjectYAML + `
services:
  api:
    http:
      hosts: [api.example]
    network:
      allow: [api.example]
`}, "caspian.yaml: services.api.http: needs a token"},
		{"Git with another token's placeholder", map[string]string{projectFile: testProjectYAML + `
services:
  gitlab:
    git:
      placeholder: $secret.other.placeholder
`}, "services.gitlab.git: placeholder must be $secret.gitlab_token.placeholder"},
		{"Git without a token in its entry", map[string]string{projectFile: testProjectYAML + `
services:
  mirror:
    git:
      placeholder: $secret.other.placeholder
`}, "services.mirror.git: needs an http in the same entry"},
		{"an entry that only removes", map[string]string{projectFile: testProjectYAML + `
services:
  ghost:
    network:
      allow_remove: [x.example]
`}, "services.ghost: the entry is empty; is the name mistyped?"},
		{"another org that the project does not list", map[string]string{
			".caspian/orgs/other/x.yaml": "services:\n  x:\n    network:\n      allow: [x.example]\n",
			projectFile:                  testProjectYAML + "include: [\"org.other:x.yaml\"]\n",
		}, "caspian.yaml: a path names the org other, which project.other_orgs does not list"},
		{"another org's secrets by a plain path", map[string]string{
			".caspian/orgs/other/secrets/t.yaml": "secrets:\n  t:\n    value: other-org-token-value\n",
			projectFile:                          testProjectYAML + "secrets:\n  include: [~/.caspian/orgs/other/secrets]\n",
		}, "caspian.yaml: a path names the org other, which project.other_orgs does not list"},
		{"another org's file by a relative path", map[string]string{
			".caspian/orgs/other/x.yaml": "services:\n  x:\n    network:\n      allow: [x.example]\n",
			projectFile:                  testProjectYAML + "include: [../../.caspian/orgs/other/x.yaml]\n",
		}, "caspian.yaml: a path names the org other, which project.other_orgs does not list"},
		{"a path that leaves the org", map[string]string{projectFile: testProjectYAML + "include: [\"org:../x.yaml\"]\n"},
			"a path in an org never leaves the org's folder"},
		{"a default that leads back to itself", map[string]string{".caspian/orgs/org1/modules/loop.yaml": `modules:
  loop:
    params:
      a: {type: string, default: "{{.b}}"}
      b: {type: string, default: "{{.a}}"}
    config:
      network:
        allow: ["{{.a}}"]
`, projectFile: testProjectYAML + "services:\n  x:\n    from: module.loop\n"},
			"leads back to itself (a -> b -> a)"},
		{"a module name that a built-in module has", map[string]string{
			".caspian/orgs/org1/modules/mine.yaml": "modules:\n  gitlab.api:\n    config:\n      network:\n" +
				"        allow: [x.example]\n",
		}, "module.gitlab.api is defined twice: built in and ~/.caspian/orgs/org1/modules/mine.yaml"},
		{"project.org outside caspian.yaml", map[string]string{"src/p1/caspian.b.yaml": "project:\n  org: org2\n"},
			"caspian.b.yaml: project.org is read from caspian.yaml alone"},
		// A file in the caspian folder would not be read: refused, so no change in it is lost without a word.
		{"a project's file in the caspian folder",
			map[string]string{"src/p1/caspian/caspian.local.yaml": "resources:\n  cpu: 1\n"},
			"~/src/p1/caspian/caspian.local.yaml: Caspian reads the project's caspian.*.yaml files beside caspian.yaml"},
		{"instances in org.yaml", map[string]string{orgFile: testOrgYAML + "instances:\n  owner: {}\n"},
			"orgs/org1/org.yaml: instances are declared in the project's files"},
		{"an include cycle", map[string]string{
			projectFile:     testProjectYAML + "include: [./a.yaml]\n",
			"src/p1/a.yaml": "include: [./b.yaml]\n",
			"src/p1/b.yaml": "include: [./a.yaml]\n",
		}, "include cycle: caspian.yaml -> a.yaml -> b.yaml -> a.yaml"},
		{"a secrets file included as configuration", map[string]string{
			projectFile:                         testProjectYAML + "include: [\"org:secrets/s.yaml\"]\n",
			".caspian/orgs/org1/secrets/s.yaml": "secrets:\n  a:\n    value: hidden-value\n",
		}, "a secrets file is never read as configuration"},
		{"an included file that does not exist",
			map[string]string{projectFile: testProjectYAML + "include: [./nothere.yaml]\n"},
			"include ~/src/p1/nothere.yaml: the file does not exist"},
		{"a plain rule that names a machine of network.hosts", map[string]string{projectFile: testProjectYAML + `
services:
  lan:
    network:
      hosts:
        box: 10.0.0.5
  web:
    network:
      allow: [box]
`}, "caspian.yaml: services.web.network: allow \"box\": box is a name of network.hosts, which only tcp:// rules use"},
		{"host.yaml's limits in a project's file", map[string]string{projectFile: testProjectYAML + `
limits:
  memory: 8GB
`}, "limits: only ~/.caspian/host.yaml sets it"},
		{"a secret in a project's file", map[string]string{projectFile: testProjectYAML + `
secrets:
  token:
    value: hidden-value
`}, "secrets.token: a secret goes in a file of a secrets folder"},
		{"a secret pasted as a text in a project's file", map[string]string{projectFile: testProjectYAML + `
secrets:
  token: hidden-value
`}, "secrets.token"},
		{"a module in a project's file", map[string]string{projectFile: testProjectYAML + `
modules:
  mine:
    config:
      env:
        A: b
`}, "modules.mine: a module goes in a file of a modules folder"},
		{"folders of modules in a modules file", map[string]string{
			".caspian/orgs/org1/modules/more.yaml": "modules:\n  include: [./other]\n"},
			"modules.include: a modules file holds modules by name"},
		{"another kind's key in a modules file", map[string]string{
			".caspian/orgs/org1/modules/more.yaml": "resources:\n  cpu: 2\n"},
			"resources: a modules file holds modules by name, under modules"},
		{"a project's key in host.yaml", map[string]string{".caspian/host.yaml": "services:\n  x:\n    env:\n      A: b\n"},
			"services: host.yaml holds this machine's limits and paths and its developer's user only"},
		{"a tool that caspian-guest does not support", map[string]string{projectFile: testProjectYAML + `
services:
  x:
    tools:
      nothere: true
`}, `caspian.yaml: line 10: services.x.tools: "nothere" is not one of`},
	}
	for _, c := range cases {
		opts := projectFixture(t, c.files)
		opts.Instance = "main"
		_, err := Load(opts)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s:\n  got  %v\n  want %s", c.name, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), "hidden-value") {
			t.Errorf("%s: the message shows a secret's value: %v", c.name, err)
		}
	}
}

// The YAML that Caspian's configuration does not use, with the message the
// developer reads.
func TestRules(t *testing.T) {
	cases := []struct{ name, yaml, want string }{
		{"a key written twice", "services:\n  a:\n    network: {}\n    network: {}\n",
			"line 4: the key network is written twice (first on line 3)"},
		{"a section written twice", "services:\n  a: false\nservices:\n  b: false\n", "the key services is written twice"},
		{"an anchor and its alias", "base: &b\n  allow: [x]\nother: *b\n", "anchors (&b) and aliases are not used"},
		{"a merge key", "a:\n  <<: {b: c}\n", "merge keys (<<) are not used"},
		{"a tag", "a: !!binary aGVsbG8=\n", "tags (!!binary) are not used"},
		{"a second document", "a: b\n---\nc: d\n", "a second document"},
		{"a number with a point", "env:\n  VERSION: 1.10\n", "1.10 reads as a float"},
		{"a date", "env:\n  DAY: 2026-12-09\n", "2026-12-09 reads as a timestamp"},
		{"a number with a leading zero", "ports:\n  022: auto\n", "write 022 as a plain number"},
		{"a wildcard without quotes", "allow: [*.example.org]\n", "a value that starts with * needs quotes"},
		{"a tab", "services:\n\tnpm: false\n", "indent with spaces"},
		{"a list at the top", "- a\n", "the file must start with a key"},
	}
	for _, c := range cases {
		_, err := readYAML([]byte(c.yaml), "test.yaml")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s:\n  got  %v\n  want %s", c.name, err, c.want)
		}
	}
	for _, fine := range []string{"", "# only a comment\n", "a:\n  # nothing here yet\n", "ports:\n  8000: auto\n"} {
		if _, err := readYAML([]byte(fine), "test.yaml"); err != nil {
			t.Errorf("%q: %v", fine, err)
		}
	}
}

// A key with nothing after it changes nothing: it never turns an entry off or
// removes a value.
func TestEmptyKeyChangesNothing(t *testing.T) {
	opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
resources:
  cpu:
services:
  gitlab:
    # with:
    #   secret: gitlab_personal
`})
	m := loadInstance(t, opts, "main")
	if entryOf(m, "gitlab").stringAt("http", "token") != "$secret.gitlab_token" {
		t.Error("an empty key changed the entry")
	}
	if m.Config.Resources.CPU != 2 {
		t.Errorf("cpu = %d, want the default", m.Config.Resources.CPU)
	}
}

// A file pins a tool's version; a later file that names the tool with true
// keeps the version.
func TestToolNamedAgainKeepsItsOptions(t *testing.T) {
	opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
services:
  tool-a:
    from: module.tools.a
    tools:
      codex:
        version: "1.2.3"
`, "src/p1/caspian.b.yaml": `
services:
  tool-a:
    tools:
      codex: true
`})
	tools := loadInstance(t, opts, "main").Config.Tools
	if len(tools) != 1 || tools[0].Name != "codex" || tools[0].Version != "1.2.3" {
		t.Errorf("tools = %+v", tools)
	}
}

// Removing an item that is not in the list, and turning off an entry that no
// earlier layer has, are warnings: the name may be mistyped.
func TestWarnings(t *testing.T) {
	opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
services:
  npm:
    network:
      allow_remove: [registry.npmjs.com]
  nmp: false
`})
	m := loadInstance(t, opts, "main")
	want := []string{
		`caspian.yaml: allow_remove: "registry.npmjs.com" is not in the list`,
		"caspian.yaml: services.nmp: false: no earlier layer has this entry",
	}
	for _, w := range want {
		if !slices.ContainsFunc(m.Warnings, func(got string) bool { return strings.Contains(got, w) }) {
			t.Errorf("no warning %q in %v", w, m.Warnings)
		}
	}
}

// An included file comes right before the file that includes it, once,
// however many files include it, with its paths relative to its own folder.
func TestIncludes(t *testing.T) {
	opts := projectFixture(t, map[string]string{
		projectFile:                testProjectYAML + "include: [./parts/a.yaml, ./parts/b.yaml]\nresources:\n  cpu: 6\n",
		"src/p1/parts/a.yaml":      "include: [./shared.yaml]\nresources:\n  cpu: 4\n  memory: 2GB\n",
		"src/p1/parts/b.yaml":      "include: [./shared.yaml]\nagents:\n  instructions: [./rules.md]\n",
		"src/p1/parts/shared.yaml": "resources:\n  memory: 1GB\n  disk: 10GB\n",
	})
	m := loadInstance(t, opts, "main")
	var titles []string
	for _, f := range m.files {
		titles = append(titles, f.title)
	}
	sameStrings(t, "layers", titles, "defaults.yaml (built in)", "orgs/org1/org.yaml", "parts/shared.yaml",
		"parts/a.yaml", "parts/b.yaml", "caspian.yaml")
	r := m.Config.Resources
	if r.CPU != 6 || r.Memory != 2<<30 || r.Disk != 10<<30 {
		t.Errorf("resources = %+v", r)
	}
	sameStrings(t, "instructions", m.Config.Instructions, filepath.Join(opts.Dir, "parts", "rules.md"))
}

// A path into another org's folder names that org, however it is written:
// through a link in the setup repository too, which a cloned repository
// could hold. project.other_orgs must list it, or another org's tokens would
// reach the project unasked.
func TestAPathIntoAnotherOrgNamesIt(t *testing.T) {
	files := map[string]string{
		".caspian/orgs/other/secrets/t.yaml": "secrets:\n  t:\n    value: other-org-token-value\n",
		projectFile:                          testProjectYAML + "secrets:\n  include: [./team-secrets]\n",
	}
	opts := projectFixture(t, files)
	if err := os.Symlink(filepath.Join(opts.Home.Dir, "orgs", "other", "secrets"),
		filepath.Join(opts.Dir, "team-secrets")); err != nil {
		t.Fatal(err)
	}
	want := "caspian.yaml: a path names the org other, which project.other_orgs does not list"
	if _, err := Load(opts); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("a link into another org: %v", err)
	}
	listed := testProjectYAML + "  other_orgs: [other]\nsecrets:\n  include: [./team-secrets]\n"
	writeFiles(t, opts.Home.User, map[string]string{projectFile: listed})
	if _, err := Load(opts); err != nil {
		t.Errorf("the org listed in project.other_orgs: %v", err)
	}
}

// A token pasted where a reference to a secret goes is refused without being
// shown, so it stays off the screen and out of logs.
func TestPastedTokenIsNeverShown(t *testing.T) {
	const token = "glpat-PASTEDTOKEN0123456789"
	for key, entry := range map[string]string{
		"services.api.http.token": "  api:\n    http:\n      hosts: [api.example]\n      token: " + token +
			"\n    network:\n      allow: [api.example]\n",
		"services.api.git.placeholder": "  api:\n    git:\n      placeholder: " + token + "\n",
	} {
		err := loadError(t, map[string]string{projectFile: testProjectYAML + "services:\n" + entry})
		if strings.Contains(err, token) || !strings.Contains(err, key+": must name a secret") {
			t.Errorf("%s: %s", key, err)
		}
	}
}

// exampleOptions copies testdata/yaml_example into a home, with the setup
// repository in ~/src/project1-caspian, and returns the options to load it.
func exampleOptions(t *testing.T) Options {
	t.Helper()
	for _, name := range []string{"XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(name, "")
	}
	user := t.TempDir()
	copyFiles(t, "testdata/yaml_example/home/.caspian", filepath.Join(user, ".caspian"))
	copyFiles(t, "testdata/yaml_example/project1-caspian", filepath.Join(user, "src", "project1-caspian"))
	return Options{Dir: filepath.Join(user, "src", "project1-caspian"),
		Home: state.Home{User: user, Dir: filepath.Join(user, ".caspian")}}
}

// copyFiles copies the files of a folder into another.
func copyFiles(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The example's instance owner prints as its two config show files, and
// its configuration has the values that the rest of Caspian reads.
func TestExample(t *testing.T) {
	opts := exampleOptions(t)
	m := loadInstance(t, opts, "owner")
	if len(m.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", m.Warnings)
	}
	for name, show := range map[string]func(*bytes.Buffer) error{
		"config-show-owner.yaml":     func(b *bytes.Buffer) error { return m.Show(b) },
		"config-show-raw-owner.yaml": func(b *bytes.Buffer) error { return m.ShowRaw(b) },
	} {
		var out bytes.Buffer
		if err := show(&out); err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join("testdata/yaml_example", name))
		if err != nil {
			t.Fatal(err)
		}
		if out.String() != string(want) {
			t.Errorf("%s differs:\n--- got\n%s", name, out.String())
		}
		// What config show prints is valid YAML that follows the rules.
		if _, err := readYAML(out.Bytes(), name); name == "config-show-owner.yaml" && err != nil {
			t.Errorf("%s is not valid: %v", name, err)
		}
	}
	c := m.Config
	if c.Org != "organization1" || c.Project.Name != "project1" || c.Resources.CPU != 2 || c.Resources.Memory != 4<<30 {
		t.Errorf("project and resources: %+v %+v", c.Project, c.Resources)
	}
	if c.Limits.Memory != 48<<30 {
		t.Errorf("limits from host.yaml: %+v", c.Limits)
	}
	if len(c.Services) != 2 {
		t.Fatalf("services: %+v", c.Services)
	}
	corp := c.Services[1]
	if corp.Name != "gitlab_corp" || corp.Token != "$secret.gitlab_corp_personal" ||
		corp.Git == nil || !slices.Equal(corp.Headers, []string{"Authorization"}) {
		t.Errorf("services: %+v", c.Services)
	}
	if len(c.Ports) != 1 || c.Ports[0] != (Port{Guest: 8000}) {
		t.Errorf("ports: %+v", c.Ports)
	}
	if len(c.Hosts) != 1 || c.Hosts[0].Name != "ci.organization1.example" {
		t.Errorf("hosts: %+v", c.Hosts)
	}
	if len(c.Mounts) != 1 || c.Mounts[0].Written != "$cache/downloads" ||
		c.Mounts[0].Host != filepath.Join(opts.Home.User, ".cache/caspian/organization1/downloads") {
		t.Errorf("mounts: %+v", c.Mounts)
	}
	sameStrings(t, "secret folders", c.SecretFolders, filepath.Join(opts.Home.Dir, "orgs/organization1/secrets"))
	var tools []string
	for _, tool := range c.Tools {
		tools = append(tools, tool.Name+"@"+tool.Version)
	}
	sameStrings(t, "tools", tools, "claude-code@2.1.332", "developer-basic@", "opencode@", "agy@", "pi@")
	if !slices.Contains(c.NetworkAllow, "github.com") || slices.Contains(c.NetworkAllow, "registry.npmjs.com") {
		t.Errorf("allow: %v", c.NetworkAllow)
	}
	loadInstance(t, opts, "main")
	loadInstance(t, opts, "")
}

// A build's network comes from its entries, as services' do: the default internet, which a file
// turns off with false, and the entries the files add. A build's entry takes network only.
func TestBuildEntries(t *testing.T) {
	opts := projectFixture(t, map[string]string{})
	if got := loadInstance(t, opts, "").Config.Build.Allow; !slices.Equal(got, []string{"*"}) {
		t.Errorf("the default build allow = %v, want the public internet", got)
	}
	opts = projectFixture(t, map[string]string{
		orgFile: testOrgYAML + "build:\n  services:\n    internet: false\n    mirror:\n      network:\n" +
			"        allow: [mirror.example.org]\n",
	})
	if got := loadInstance(t, opts, "").Config.Build.Allow; !slices.Equal(got, []string{"mirror.example.org"}) {
		t.Errorf("build allow = %v, want the org's mirror alone", got)
	}
	err := loadError(t, map[string]string{projectFile: testProjectYAML + "build:\n  services:\n    x:\n      env:\n" +
		"        A: b\n"})
	if !strings.Contains(err, "build.services.x has no key env; the keys here are network") {
		t.Errorf("a build's entry with env: %s", err)
	}
}

// validateWith checks values against a schema that the loader does not use, such as a project's
// own.
func validateWith(sch *jsonschema.Schema, t *table) error {
	encoded, err := json.Marshal(plain(&value{data: t}))
	if err != nil {
		return err
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	var invalid *jsonschema.ValidationError
	if err := sch.Validate(instance); errors.As(err, &invalid) {
		return invalid
	}
	return nil
}

// memory_min is 1 GB when no file sets it, or the memory when that is smaller; a file's value
// stands; one above the memory is refused, and one below 1 GB gets a warning, unless the memory is
// itself below 1 GB.
func TestMemoryMin(t *testing.T) {
	cases := []struct {
		name            string
		yaml            string
		instance, build int64
		warning         string
	}{
		{"no file sets it", "", 1 << 30, 1 << 30, ""},
		{"a memory below 1 GB", "resources:\n  memory: 512MB\n", 512 << 20, 1 << 30, ""},
		{"set for an instance", "resources:\n  memory: 8GB\n  memory_min: 2GB\n", 2 << 30, 1 << 30, ""},
		{"set for the builder VM", "build:\n  resources:\n    memory_min: 2GB\n", 1 << 30, 2 << 30, ""},
		{"equal to the memory", "resources:\n  memory: 2GB\n  memory_min: 2GB\n", 2 << 30, 1 << 30, ""},
		{"1 GB for a large memory", "resources:\n  memory: 24GB\n  memory_min: 1GB\n", 1 << 30, 1 << 30, ""},
		{"below 1 GB", "resources:\n  memory: 4GB\n  memory_min: 512MB\n", 512 << 20, 1 << 30,
			"caspian.yaml: resources.memory_min (512MB) is below 1GB, which is too little for a VM that runs an agent"},
		{"below 1 GB for the builder VM", "build:\n  resources:\n    memory_min: 256MB\n", 1 << 30, 256 << 20,
			"caspian.yaml: build.resources.memory_min (256MB) is below 1GB"},
		{"below 1 GB with a memory below 1 GB", "resources:\n  memory: 512MB\n  memory_min: 256MB\n", 256 << 20,
			1 << 30, ""},
	}
	for _, c := range cases {
		m := loadInstance(t, projectFixture(t, map[string]string{projectFile: testProjectYAML + c.yaml}), "main")
		if got := m.Config.Resources.MemoryMin; got != c.instance {
			t.Errorf("%s: resources.memory_min = %d, want %d", c.name, got, c.instance)
		}
		if got := m.Config.Build.MemoryMin; got != c.build {
			t.Errorf("%s: build.resources.memory_min = %d, want %d", c.name, got, c.build)
		}
		warned := strings.Join(m.Warnings, "\n")
		if (c.warning == "") != (warned == "") || !strings.Contains(warned, c.warning) {
			t.Errorf("%s: warnings %q, want %q", c.name, warned, c.warning)
		}
	}
	for yaml, want := range map[string]string{
		"resources:\n  memory: 2GB\n  memory_min: 4GB\n": "caspian.yaml: resources.memory_min (4GB) is above the " +
			"memory (2GB)",
		"build:\n  resources:\n    memory_min: 8GB\n": "caspian.yaml: build.resources.memory_min (8GB) is above " +
			"the memory (4GB)",
		"resources:\n  memory_min: lots\n": "memory_min",
	} {
		opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + yaml})
		opts.Instance = "main"
		if _, err := Load(opts); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want %q", yaml, err, want)
		}
	}
}
