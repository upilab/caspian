// Tests for secrets files: what they hold, what they refuse, and that no message shows a
// secret's value.
package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/config"
	"caspian/internal/state"
)

// writeSecrets writes files into a new secrets folder and returns it.
func writeSecrets(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "secrets")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A secrets file defines secrets with their placeholders; their values
// are read only when asked for.
func TestSecretsFile(t *testing.T) {
	dir := writeSecrets(t, map[string]string{
		"gitlab.yaml": `# The company's GitLab.
secrets:
  gitlab_corp_token:
    value: glpat-real-value-1
    placeholder: glpat-caspian-placeholder-gitlab_corp_token

  partner_gitlab_key:
    value: "12345678901234567890"
`,
		"llm.yaml": "secrets:\n  anthropic_api_key:\n    value: sk-ant-api03-real\n",
		// Only .yaml files are secrets files.
		"notes.txt": "anthropic_api_key: sk-ant-api03-other\n",
	})
	store, err := Load([]Folder{{Path: dir, Required: true}})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range store.Secrets {
		names = append(names, s.Name)
	}
	if got := strings.Join(names, " "); got != "anthropic_api_key gitlab_corp_token partner_gitlab_key" {
		t.Errorf("secrets: %s", got)
	}
	if s, _ := store.Find("gitlab_corp_token"); s.Placeholder != "glpat-caspian-placeholder-gitlab_corp_token" {
		t.Errorf("placeholder: %q", s.Placeholder)
	}
	if s, _ := store.Find("partner_gitlab_key"); s.Placeholder == "" {
		t.Error("a secret without a placeholder gets the proposal")
	}
	if v, err := store.Value("gitlab_corp_token"); err != nil || v != "glpat-real-value-1" {
		t.Errorf("value: %v", err)
	}
	if v, err := store.Value("partner_gitlab_key"); err != nil || v != "12345678901234567890" {
		t.Errorf("a value in quotes: %v", err)
	}
}

// What a YAML secrets file may not hold. No message shows the value.
func TestSecretsFileRefusals(t *testing.T) {
	const value = "glpat-hidden-value-77"
	cases := []struct{ name, content, want string }{
		{"invalid YAML around the value", "secrets:\n  a:\n    value: " + value + ": more\n",
			"line 3 is not valid YAML (the parser's message is not shown"},
		{"a value that is not a text", "secrets:\n  a:\n    value: 1234567890123456\n",
			"line 3: secret a: value must be a text; put it in quotes"},
		{"another key", "secrets:\n  a:\n    value: " + value + "\n    note: x\n",
			"secret a: a secret has a value and a placeholder, not note"},
		{"another section", "services:\n  a: false\n", "a secrets file holds only secrets:"},
		{"a secret without a value", "secrets:\n  a:\n    placeholder: glpat-caspian-placeholder-a\n",
			"secret a has no value"},
		{"an anchor", "secrets:\n  a:\n    value: &v " + value + "\n", "value must be a text"},
		{"a placeholder that holds the value", "secrets:\n  a:\n    value: " + value + "\n    placeholder: x-" + value + "\n",
			"secret a:"},
	}
	for _, c := range cases {
		dir := writeSecrets(t, map[string]string{"s.yaml": c.content})
		_, err := Load([]Folder{{Path: dir, Required: true}})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s:\n  got  %v\n  want %s", c.name, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), value) {
			t.Errorf("%s: the message shows the value: %v", c.name, err)
		}
	}
}

// A name defined in two files is refused with both files named.
func TestSecretDefinedTwice(t *testing.T) {
	dir := writeSecrets(t, map[string]string{
		"a.yaml": "secrets:\n  token:\n    value: glpat-one-value-1\n",
		"b.yaml": "secrets:\n  token:\n    value: glpat-two-value-2\n",
	})
	_, err := Load([]Folder{{Path: dir, Required: true}})
	if err == nil || !strings.Contains(err.Error(), "secret token is defined twice") {
		t.Errorf("got %v", err)
	}
}

// The example's configuration names its secrets folder, and every
// secret it uses is there.
func TestForProjectOfTheExample(t *testing.T) {
	for _, name := range []string{"XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(name, "")
	}
	user := t.TempDir()
	copyFolder(t, "../config/testdata/yaml_example/home/.caspian", filepath.Join(user, ".caspian"))
	copyFolder(t, "../config/testdata/yaml_example/project1-caspian", filepath.Join(user, "src", "project1-caspian"))
	for _, instance := range []string{"main", "owner"} {
		merged, err := config.Load(config.Options{Dir: filepath.Join(user, "src", "project1-caspian"),
			Instance: instance, Home: state.Home{User: user, Dir: filepath.Join(user, ".caspian")}})
		if err != nil {
			t.Fatal(err)
		}
		store, err := ForProject(merged.Config)
		if err != nil {
			t.Fatalf("%s: %v", instance, err)
		}
		// owner uses the developer's own token instead of the agent's.
		if used := Used(merged.Config, "gitlab_corp_token"); used != (instance == "main") {
			t.Errorf("%s: gitlab_corp_token used = %v", instance, used)
		}
		if _, ok := store.Find("anthropic_api_key"); !ok {
			t.Errorf("%s: no anthropic_api_key", instance)
		}
	}
}

// copyFolder copies the files of a folder into another.
func copyFolder(t *testing.T, from, to string) {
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
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}
