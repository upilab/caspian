// Tests of the project's own schema: what it suggests, what it marks, and that it holds names only.
//
// These tests need no VM.
package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"caspian/schema"
)

// The built-in schema compiles in a folder that was removed, where a command may run: the
// library must not need the current folder.
func TestSchemasCompileInARemovedFolder(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if mustCompile("caspian.schema.json", schema.Caspian) == nil {
		t.Error("the schema did not compile")
	}
}

// The schema, read and written again, is the same text: the project's schema keeps its order.
func TestOrderedSchemaRoundTrip(t *testing.T) {
	out, err := encodeOrdered(mustDecode(schema.Caspian))
	if err != nil || !bytes.Equal(out, schema.Caspian) {
		t.Errorf("written again, the schema differs (%v)", err)
	}
}

// compileProjectSchema compiles a project's schema, as an editor would read it.
func compileProjectSchema(t *testing.T, data []byte) *jsonschema.Schema {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("caspian.schema.json", doc); err != nil {
		t.Fatal(err)
	}
	return compiler.MustCompile("caspian.schema.json")
}

// The example project's schema accepts every configuration file of the example, refuses a
// parameter that a module does not have, and holds the secrets' names, never their values.
func TestProjectSchema(t *testing.T) {
	opts := exampleOptions(t)
	opts.Instance = "owner"
	m, err := Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	data, err := m.ProjectSchema([]string{"gitlab_corp_token", "anthropic_api_key"})
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{`"module.gitlab.api"`, `"$secret.gitlab_corp_token"`,
		`"$secret.anthropic_api_key.placeholder"`, `"with.gitlab.api"`, `"gitlab_corp": {`} {
		if !strings.Contains(text, want) {
			t.Errorf("the schema lacks %s", want)
		}
	}
	if strings.Contains(text, "glpat-") || strings.Contains(text, "sk-ant-") {
		t.Error("the schema holds a secret's value")
	}
	sch := compileProjectSchema(t, data)
	for _, path := range []string{
		filepath.Join(opts.Dir, "caspian.yaml"), filepath.Join(opts.Dir, "caspian.other.yaml"),
		filepath.Join(opts.Dir, "caspian.local.yaml"), filepath.Join(opts.Home.Org("organization1"), "org.yaml"),
	} {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		data, err := readYAML(content, filepath.Base(path))
		if err != nil {
			t.Fatal(err)
		}
		if err := validateWith(sch, data); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	for doc, want := range map[string]string{
		"services:\n  gitlab_corp:\n    with:\n      hostt: x\n":                                       "hostt",
		"services:\n  mine:\n    from: module.gitlab.api\n    with:\n      lfs: 'true'\n":              "lfs",
		"services:\n  mine:\n    from: module.gitlab.api\n    with:\n      hostt: x\n":                 "hostt",
		"instances:\n  owner:\n    services:\n      gitlab_corp:\n        with:\n          hostt: x\n": "hostt",
		// What only another kind of file holds, as Caspian refuses it in a project's files.
		"limits:\n  memory: 8GB\n":                       "limits",
		"secrets:\n  token:\n    value: x\n":             "token",
		"modules:\n  mine:\n    config: {env: {A: b}}\n": "mine",
	} {
		data, err := readYAML([]byte(doc), "doc")
		if err != nil {
			t.Fatal(err)
		}
		if err := validateWith(sch, data); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %s refused", doc, err, want)
		}
	}
	// The folders of secrets and modules files stay.
	folders, _ := readYAML([]byte("secrets:\n  include: [./secrets]\nmodules:\n  include: [./modules]\n"), "doc")
	if err := validateWith(sch, folders); err != nil {
		t.Errorf("the folders of secrets and modules files: %v", err)
	}
	// A module that the schema does not know, or a secret: accepted, as Caspian decides.
	unknown := "services:\n  x:\n    from: module.other.thing\n    http:\n      token: $secret.other\n"
	data2, _ := readYAML([]byte(unknown), "doc")
	if err := validateWith(sch, data2); err != nil {
		t.Errorf("an unknown module or secret is not marked: %v", err)
	}
}
