// Tests for the secrets folders.
//
// These tests need no VM. They check learning names and reading values only on request,
// refusing duplicates and invalid files, never showing values in errors, folder and file modes,
// `caspian secret set` and `rm`, a reader that follows its file, and placeholders.
package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeSecretFile writes a secrets file with mode 0600.
func writeSecretFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadLearnsNamesAndReadsValuesOnRequest(t *testing.T) {
	org := filepath.Join(t.TempDir(), "secrets")
	project := filepath.Join(t.TempDir(), "project1")
	gitlab := writeSecretFile(t, org, "gitlab.yaml",
		"secrets:\n  gitlab_token:\n    value: glpat-one\n  partner_token:\n    value: glpat-two\n")
	writeSecretFile(t, project, "llm.yaml", "secrets:\n  anthropic_api_key:\n    value: sk-ant-three\n")
	store, err := Load([]Folder{{Path: org}, {Path: project, Required: true}})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range store.Secrets {
		names = append(names, s.Name)
	}
	if got := strings.Join(names, " "); got != "anthropic_api_key gitlab_token partner_token" {
		t.Errorf("names: %s", got)
	}
	missing := store.Missing([]string{"$secret.gitlab_token", "$secret.nope"})
	if len(missing) != 1 || missing[0] != "nope" {
		t.Errorf("missing: %v", missing)
	}
	// The value is read from the file when asked for, so an edit by hand
	// takes effect.
	writeSecretFile(t, org, "gitlab.yaml",
		"secrets:\n  gitlab_token:\n    value: glpat-new\n  partner_token:\n    value: glpat-two\n")
	if value, err := store.Value("gitlab_token"); err != nil || value != "glpat-new" {
		t.Errorf("value: %q %v", value, err)
	}
	if secret, _ := store.Find("partner_token"); secret.File != gitlab {
		t.Errorf("file: %s", secret.File)
	}
}

func TestLoadRefuses(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content map[string]string
		want    string
	}{
		{"duplicate across files", map[string]string{
			"a.yaml": "secrets:\n  token:\n    value: x\n", "b.yaml": "secrets:\n  token:\n    value: y\n"},
			"defined twice: in"},
		{"other content", map[string]string{"a.yaml": "secrets:\n  token:\n    value: x\nnetwork:\n  allow: []\n"},
			"a secrets file holds only secrets:"},
		{"no value", map[string]string{"a.yaml": "secrets:\n  token: {}\n"}, "has no value"},
		{"bad name", map[string]string{"a.yaml": "secrets:\n  a b:\n    value: x\n"}, "secret name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tc.content {
				writeSecretFile(t, dir, name, content)
			}
			_, err := Load([]Folder{{Path: dir}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %v, want %q", err, tc.want)
			}
		})
	}
}

func TestSyntaxErrorsNeverShowTheValue(t *testing.T) {
	dir := t.TempDir()
	writeSecretFile(t, dir, "a.yaml", "secrets:\n  token:\n    value: \"glpat-SECRETVALUE\n")
	_, err := Load([]Folder{{Path: dir}})
	if err == nil || strings.Contains(err.Error(), "SECRETVALUE") || !strings.Contains(err.Error(), "line 3") {
		t.Errorf("error %v: want the line, never the value", err)
	}
}

func TestFoldersAndModes(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none")
	if _, err := Load([]Folder{{Path: missing}}); err != nil {
		t.Errorf("an org without secrets folder has no secrets: %v", err)
	}
	if _, err := Load([]Folder{{Path: missing, Required: true}}); err == nil {
		t.Error("a folder the project adds must exist")
	}
	dir := t.TempDir()
	path := writeSecretFile(t, dir, "a.yaml", "secrets:\n  token:\n    value: x\n")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := Load([]Folder{{Path: dir}})
	if err != nil || len(store.Warnings) == 0 || !strings.Contains(strings.Join(store.Warnings, " "), "chmod 600") {
		t.Errorf("a readable file warns: %v %v", err, store)
	}
}

func TestSetAndRemove(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	if err := Set(dir, "gitlab_token", `glpat-"quoted"\value`, "glpat-caspian-placeholder-gitlab_token"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "gitlab_token.yaml"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode: %v %v", info, err)
	}
	if folder, _ := os.Stat(dir); folder.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", folder.Mode())
	}
	store, err := Load([]Folder{{Path: dir}})
	if err != nil {
		t.Fatal(err)
	}
	if value, _ := store.Value("gitlab_token"); value != `glpat-"quoted"\value` {
		t.Errorf("value round trip: %q", value)
	}
	if secret, _ := store.Find("gitlab_token"); secret.Placeholder != "glpat-caspian-placeholder-gitlab_token" {
		t.Errorf("the placeholder is written with the value: %q", secret.Placeholder)
	}
	if err := Set(dir, "gitlab_token", "glpat-replaced", "glpat-caspian-placeholder-gitlab_token"); err != nil {
		t.Errorf("set replaces a value it wrote: %v", err)
	}
	writeSecretFile(t, dir, "hand.yaml", "secrets:\n  a:\n    value: x\n  b:\n    value: y\n")
	if err := Set(dir, "c", "z", "glpat-caspian-placeholder-gitlab_token"); err == nil ||
		!strings.Contains(err.Error(), "secret gitlab_token already has the placeholder") {
		t.Errorf("another secret's placeholder is refused: %v", err)
	}
	if err := Set(dir, "a", "z", "caspian-placeholder-a"); err == nil || !strings.Contains(err.Error(), "hand.yaml") {
		t.Errorf("a secret defined by hand elsewhere is refused: %v", err)
	}
	if err := Remove(dir, "a"); err == nil || !strings.Contains(err.Error(), "by hand") {
		t.Errorf("removing from a hand-written file is refused: %v", err)
	}
	if err := Remove(dir, "gitlab_token"); err != nil {
		t.Errorf("remove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "gitlab_token.yaml")); !os.IsNotExist(err) {
		t.Error("the file is gone")
	}
}

func TestReaderFollowsTheFile(t *testing.T) {
	dir := t.TempDir()
	path := writeSecretFile(t, dir, "token.yaml", "secrets:\n  token:\n    value: first\n")
	store, err := Load([]Folder{{Path: dir}})
	if err != nil {
		t.Fatal(err)
	}
	read, err := store.Reader("token")
	if err != nil {
		t.Fatal(err)
	}
	if value, err := read(); err != nil || value != "first" {
		t.Fatalf("first read: %q %v", value, err)
	}
	if err := os.WriteFile(path, []byte("secrets:\n  token:\n    value: second\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if value, err := read(); err != nil || value != "second" {
		t.Errorf("a replaced secret is read again: %q %v", value, err)
	}
	if _, err := store.Reader("missing"); err == nil {
		t.Error("a missing secret has no reader")
	}
}

func TestPlaceholders(t *testing.T) {
	proposals := map[string]string{
		"glpat-abcdefghij":          "glpat-caspian-placeholder-t",
		"sk-ant-oat01-abcdefghij":   "sk-ant-oat01-caspian-placeholder-t",
		"sk-ant-api03-abcdefghij":   "sk-ant-api03-caspian-placeholder-t",
		"github_pat_11ABCDEF_ghijk": "github_pat_caspian-placeholder-t",
		"aB3_x9Kd-Zq7-random":       "caspian-placeholder-t", // no known prefix: nothing of the token
	}
	for value, want := range proposals {
		if got := ProposePlaceholder("t", value); got != want {
			t.Errorf("ProposePlaceholder(%q) = %q, want %q", value, got, want)
		}
	}
	refused := map[string]string{
		"glpat-real-token-1234":                  "may not be or contain the secret's value",
		"x-glpat-real-token-1234-x":              "may not be or contain the secret's value",
		"short-one":                              "at least 16 characters",
		"caspian placeholder with spaces":        "only letters, digits",
		"caspian-placeholder/with-a-slash-in-it": "only letters, digits",
	}
	for placeholder, want := range refused {
		err := CheckPlaceholder("glpat-real-token-1234", placeholder)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("CheckPlaceholder(%q) = %v, want %q", placeholder, err, want)
		} else if strings.Contains(err.Error(), "real-token") {
			t.Errorf("the message shows the value: %v", err)
		}
	}

	// A file names its placeholder, or gets the proposal; one that cannot
	// stand in for its value is refused without showing either.
	dir := t.TempDir()
	writeSecretFile(t, dir, "a.yaml", "secrets:\n  named:\n    value: glpat-one-token-123\n"+
		"    placeholder: glpat-my-own-placeholder\n  plain:\n    value: sk-ant-oat01-two\n")
	store, err := Load([]Folder{{Path: dir}})
	if err != nil {
		t.Fatal(err)
	}
	named, _ := store.Find("named")
	plain, _ := store.Find("plain")
	if named.Placeholder != "glpat-my-own-placeholder" || plain.Placeholder != "sk-ant-oat01-caspian-placeholder-plain" {
		t.Errorf("placeholders %q and %q", named.Placeholder, plain.Placeholder)
	}
	writeSecretFile(t, dir, "b.yaml",
		"secrets:\n  bad:\n    value: glpat-three-token\n    placeholder: glpat-three-token\n")
	if _, err := Load([]Folder{{Path: dir}}); err == nil || strings.Contains(err.Error(), "three-token") {
		t.Errorf("a placeholder that is the value is refused without showing it: %v", err)
	}
	// Two secrets with one placeholder: the proxy could not tell them apart.
	writeSecretFile(t, dir, "b.yaml", "secrets:\n  copy:\n    value: x-other-value\n"+
		"    placeholder: glpat-my-own-placeholder\n")
	store, err = Load([]Folder{{Path: dir}})
	if err != nil {
		t.Fatal(err)
	}
	if a, b, same := store.SamePlaceholder(); !same || a.Name == b.Name {
		t.Errorf("two secrets with the same placeholder are found: %v %v %v", a, b, same)
	}
}
