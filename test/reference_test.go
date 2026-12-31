// Tests of the user documentation's reference pages about the configuration. They need no KVM.
//
// The pages are written by hand. These tests find what a change of the code leaves out of them: a
// key of the schema, or a built-in module with its options and the hosts that it opens. The
// commands have the same test beside each program (cmd/caspian, cmd/caspian-guest).

package test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"caspian/schema"
)

// keyRow is a row of a table whose first column is a key of the configuration.
var keyRow = regexp.MustCompile("(?m)^\\| `([a-z][^` ]*)` \\|")

// sameKeys are parts of the schema that repeat keys which the page has elsewhere, so one row
// stands for all of them.
var sameKeys = []string{"instances.<name>", "modules.<name>.config", "modules.<name>.when.<name>"}

func TestDocumentationHasEveryKey(t *testing.T) {
	var root map[string]any
	if err := json.Unmarshal(schema.Caspian, &root); err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	schemaKeys(root, root, "", nil, keys)
	var documented []string
	for _, m := range keyRow.FindAllStringSubmatch(readReference(t, "keys.md"), -1) {
		documented = append(documented, m[1])
	}
	for key := range keys {
		if !slices.Contains(documented, key) && !coveredByAnother(key, keys, documented) {
			t.Errorf("doc/configuration/keys.md has no row for the key %s", key)
		}
	}
	for _, key := range documented {
		if !keys[key] {
			t.Errorf("doc/configuration/keys.md has a row for %s, which the schema does not have", key)
		}
	}
}

// coveredByAnother reports whether a key needs no row of its own: a section whose keys have rows,
// a chosen name whose section has one, the _remove and _clear of a list, or a part of the schema
// that repeats other keys.
func coveredByAnother(key string, keys map[string]bool, documented []string) bool {
	for _, same := range sameKeys {
		if strings.HasPrefix(key, same+".") {
			return true
		}
	}
	if section, ok := strings.CutSuffix(key, ".<name>"); ok && slices.Contains(documented, section) {
		return true
	}
	for _, ending := range []string{"_remove", "_clear"} {
		if list, ok := strings.CutSuffix(key, ending); ok && keys[list] {
			return true
		}
	}
	return slices.ContainsFunc(documented, func(d string) bool { return strings.HasPrefix(d, key+".") })
}

// schemaKeys adds the path of every key below a part of the schema, such as resources.memory. A
// name that the developer chooses is <name>.
func schemaKeys(root, node map[string]any, path string, followed []string, keys map[string]bool) {
	if ref, ok := node["$ref"].(string); ok && !slices.Contains(followed, ref) {
		target := root
		for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
			target, _ = target[part].(map[string]any)
		}
		schemaKeys(root, target, path, append(slices.Clone(followed), ref), keys)
	}
	below := func(name string, value any) {
		child, ok := value.(map[string]any)
		if !ok {
			return
		}
		key := strings.TrimPrefix(path+"."+name, ".")
		keys[key] = true
		schemaKeys(root, child, key, followed, keys)
	}
	properties, _ := node["properties"].(map[string]any)
	for name, value := range properties {
		below(name, value)
	}
	below("<name>", node["additionalProperties"])
	for _, choice := range []string{"allOf", "anyOf", "oneOf"} {
		parts, _ := node[choice].([]any)
		for _, part := range parts {
			if child, ok := part.(map[string]any); ok {
				schemaKeys(root, child, path, followed, keys)
			}
		}
	}
}

func TestDocumentationHasEveryModule(t *testing.T) {
	page := readReference(t, "modules.md")
	files, err := filepath.Glob("../internal/config/modules/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no built-in modules: %v", err)
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var modules struct {
			Modules map[string]struct {
				Params map[string]struct{ Default any }
				Config struct {
					Network struct{ Allow []string }
				}
			}
		}
		if err := yaml.Unmarshal(content, &modules); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for name, module := range modules.Modules {
			want := []string{"module." + name}
			for param, p := range module.Params {
				want = append(want, param)
				// A default that holds a template depends on the entry's name.
				if value, ok := p.Default.(string); ok && !strings.Contains(value, "{{") {
					want = append(want, value)
				}
			}
			for _, host := range module.Config.Network.Allow {
				if !strings.Contains(host, "{{") {
					want = append(want, host)
				}
			}
			for _, text := range want {
				if !strings.Contains(page, "`"+text+"`") {
					t.Errorf("doc/configuration/modules.md does not have `%s` of module.%s", text, name)
				}
			}
		}
	}
}

// readReference returns a page about the configuration that the tests compare with the code.
func readReference(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", docFolder, "configuration", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}
