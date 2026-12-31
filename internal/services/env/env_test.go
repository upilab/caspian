// Tests for the variables the host process gives the VM.
//
// These tests need no VM. They check that references to secrets are replaced: a placeholder
// reference by the placeholder, and a value reference by the value.
package env

import (
	"os"
	"path/filepath"
	"testing"

	"caspian/internal/config"
	"caspian/internal/secrets"
)

func TestAddReplacesReferences(t *testing.T) {
	dir := t.TempDir()
	content := "secrets:\n  t:\n    value: glpat-real-value\n    placeholder: glpat-placeholder-of-t\n"
	if err := os.WriteFile(filepath.Join(dir, "t.yaml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := secrets.Load([]secrets.Folder{{Path: dir}})
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	vars := []config.EnvVar{
		{Name: "TOKEN", Value: "$secret.t.placeholder"},
		{Name: "HEADER", Value: "Bearer $secret.t.placeholder"},
		{Name: "BOTH", Value: "$secret.t:$secret.t.placeholder"}, // [env] may hold a value, with a warning
		{Name: "PLAIN", Value: "gitlab.organization1.example"},
	}
	if err := Add(vars, store, env); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"TOKEN": "glpat-placeholder-of-t", "HEADER": "Bearer glpat-placeholder-of-t",
		"BOTH": "glpat-real-value:glpat-placeholder-of-t", "PLAIN": "gitlab.organization1.example"}
	for name, value := range want {
		if env[name] != value {
			t.Errorf("%s = %q, want %q", name, env[name], value)
		}
	}
	if err := Add([]config.EnvVar{{Name: "X", Value: "$secret.missing.placeholder"}}, store, env); err == nil {
		t.Error("a placeholder of a secret that does not exist is an error")
	}
}
