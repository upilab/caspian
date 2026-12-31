// Tests for the tools Caspian supports and the tools that the configuration names.
//
// These tests need no VM. They check the list of tools, and that the tools are read from the
// configuration file as `caspian config show` prints it, with each tool's version, and from the
// build argument, which holds them as YAML.

package tools

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestNames(t *testing.T) {
	want := []string{"agy", "claude-code", "codex", "developer-basic", "opencode", "pi"}
	if got := Names(); !slices.Equal(got, want) {
		t.Errorf("Names() = %v", got)
	}
	if !Supported("pi") || !Supported("agy") || Supported("base") || Supported("unknown") {
		t.Error("Supported knows the tools' scripts, and base.sh is none of them")
	}
	for _, name := range Names() {
		if Description(name) == "" {
			t.Errorf("Description(%q) is empty", name)
		}
	}
	if Description("unknown") != "" {
		t.Errorf("Description(unknown) = %q, want empty", Description("unknown"))
	}
}

func TestConfigured(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	config := `# organization1.project1.main — layers, most general first:
#   defaults.yaml (built in)

project:
  name: project1                                 # caspian.yaml

services:
  opencode:                                      # module.tools.opencode
    tools:
      opencode: true                             # module.tools.opencode
  claude-code:                                   # module.tools.claude-code
    tools:
      claude-code:
        version: "2.1.300"                       # caspian.yaml
    network:
      allow: [claude.ai, downloads.claude.ai]    # module.tools.claude-code
  lan:
    network:
      allow: [tcp://10.20.0.0/24]                # caspian.yaml

# Entries that are off:
#   pi                 caspian.yaml
`
	if err := os.WriteFile(path, []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Configured(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []Tool{{Name: "claude-code", Version: "2.1.300"}, {Name: "opencode"}}
	if !slices.Equal(got, want) {
		t.Errorf("Configured = %v, want %v", got, want)
	}
	if _, err := Parse([]byte("services:\n  x:\n    tools:\n      pi: false\n")); err == nil ||
		!strings.Contains(err.Error(), "a tool is true or its options") {
		t.Errorf("a tool that is false: %v", err)
	}
	if got, err := Configured(filepath.Join(t.TempDir(), "missing.yaml")); err != nil || got != nil {
		t.Errorf("no file, no tools: %v (%v)", got, err)
	}
}

func TestDocument(t *testing.T) {
	tools := []Tool{{Name: "claude-code", Version: "2.1.300"}, {Name: "developer-basic"}}
	doc := Document(tools)
	if doc != "claude-code: {version: \"2.1.300\"}\ndeveloper-basic: true\n" {
		t.Errorf("Document =\n%s", doc)
	}
	if got, err := ParseArg([]byte(doc)); err != nil || !slices.Equal(got, tools) {
		t.Errorf("ParseArg = %v (%v)", got, err)
	}
	if got := Document(nil); got != "{}\n" {
		t.Errorf("no tools, the empty mapping, so a declared argument is never empty: %q", got)
	}
	if got, err := ParseArg([]byte(Document(nil))); err != nil || len(got) != 0 {
		t.Errorf("no tools: %v (%v)", got, err)
	}
	t.Setenv("CASPIAN_TOOLS", "pi: true\n")
	if got, err := Here(); err != nil || !slices.Equal(got, []Tool{{Name: "pi"}}) {
		t.Errorf("in a build, the argument: %v (%v)", got, err)
	}
	t.Setenv("CASPIAN_TOOLS", "pi: [")
	if _, err := Here(); err == nil || !strings.Contains(err.Error(), "CASPIAN_TOOLS") {
		t.Errorf("a broken argument says which: %v", err)
	}
}
