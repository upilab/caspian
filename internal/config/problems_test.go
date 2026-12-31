// Tests of the problems that a file's check reports, in the developer's words.
//
// These tests need no VM.
package config

import (
	"strings"
	"testing"
)

// Each mistake of the exploratory test of 2026-12-10 is said as what the key takes, with an
// example or the key the developer most likely meant, never as the schema's types or patterns.
func TestProblemsInPlainWords(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"resources:\n  memory: 4\n",
			"line 2: resources.memory: must be a size: a whole number and MB, GB or TB, without a space, " +
				"such as 4GB"},
		{"resources:\n  memory: 4 GB\n",
			`line 2: resources.memory: "4 GB" is not a size`},
		{"resources:\n  disks: 40GB\n",
			"line 2: resources has no key disks; did you mean disk?"},
		{"resource:\n  cpu: 2\n",
			"line 1: there is no key resource at the top of the file; did you mean resources?"},
		{"resources: memory 4GB\n",
			"line 1: resources: must hold keys, each followed by a colon, such as cpu: …"},
		{"project:\n  name: Shop\n",
			`line 2: project.name: "Shop" is not a name: lower-case letters, digits, - and _`},
		{"services:\n  x:\n    form: module.tools.pi\n",
			"line 3: services.x has no key form; did you mean from?"},
		{"resources:\n  cpu: four\n",
			"line 2: resources.cpu: must be a whole number"},
		{"timezone: Europe/Lisbon\n",
			"line 1: there is no key timezone at the top of the file; it goes under system"},
		{"services:\n  x:\n    tools:\n      claude-cod: true\n",
			`"claude-cod" is not one of developer-basic, agy, claude-code, codex, opencode, pi; ` +
				"did you mean claude-code?"},
		{"services:\n  x:\n    from: tools.pi\n",
			`line 3: services.x.from: "tools.pi" is not a module`},
		{"services:\n  x:\n    env:\n      1A: b\n",
			`line 4: services.x.env: "1A" is not a variable's name`},
	} {
		text, want := c.text, c.want
		data, err := readYAML([]byte(text), "caspian.yaml")
		if err != nil {
			t.Fatal(err)
		}
		err = validate(data)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", text, err, want)
		}
		for _, schemaWords := range []string{"got ", "want ", "pattern", "not allowed here", "^"} {
			if err != nil && strings.Contains(err.Error(), schemaWords) {
				t.Errorf("%q: the schema's words %q in %v", text, schemaWords, err)
			}
		}
	}
}

// Every pattern of the schemas has words, so no message shows a regular expression.
func TestEveryPatternHasWords(t *testing.T) {
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case schemaNode:
			if p, ok := x["pattern"].(string); ok {
				if _, ok := patternPhrases[p]; !ok {
					t.Errorf("the pattern %s has no words in patternPhrases", p)
				}
			}
			for _, child := range x {
				walk(child)
			}
		case []any:
			for _, child := range x {
				walk(child)
			}
		}
	}
	walk(decodedSchema())
}
