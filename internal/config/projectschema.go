// The project's own schema, for editors: .caspian.schema.json in the setup repository's caspian
// folder.
//
// It is the schema of configuration files with what only the project knows: the names of its
// entries, of the modules it can use and of its secrets, and each module's parameters under
// `with:`. A name is a suggestion, never a rule: where the schema cannot know, it accepts, so it
// never refuses what Caspian accepts. It holds names only, never a secret's value.
//
// Key responsibilities:
//
//   - Suggestions: the modules after from, $secret.<name> after a token, the placeholders after a
//     git placeholder and in env, each beside the rule it had, so editors complete them.
//   - Parameters: under with:, the parameters of the entry's module, by the entry's name or by its
//     from in the same file; a parameter that the module does not have is marked, as Caspian
//     refuses it.
//   - Writing: [Merged.WriteProjectSchema] writes the file only when it differs; JSON keeps the
//     schema's order of keys.

package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"caspian/internal/state"
	"caspian/schema"
)

// ProjectSchemaFile is the project's own schema, in its setup repository's caspian folder.
const ProjectSchemaFile = ".caspian.schema.json"

// dropKeys removes keys from a decoded part of the schema, and from its keys' order.
func dropKeys(n schemaNode, keys ...string) {
	for _, key := range keys {
		delete(n, key)
	}
	n[orderKey] = slices.DeleteFunc(slices.Clone(ordered(n)), func(k string) bool { return slices.Contains(keys, k) })
}

// ProjectSchema returns the project's own schema. secrets are the names of the secrets that the
// project's folders define.
func (m *Merged) ProjectSchema(secrets []string) ([]byte, error) {
	root := mustDecode(schema.Caspian)
	delete(root, "$id")
	// A project's files hold neither host.yaml's keys nor secrets and modules themselves, only
	// the folders that hold them, so the editor marks those as Caspian refuses them.
	keys := root["properties"].(schemaNode)
	dropKeys(keys, "limits", "paths")
	for _, section := range []string{"secrets", "modules"} {
		folders := keys[section].(schemaNode)
		dropKeys(folders, "propertyNames")
		folders["additionalProperties"] = false
	}
	root["title"] = "Caspian configuration of " + m.Config.Org + "." + m.Config.Project.Name
	root["description"] = "Written by Caspian for this project from its configuration; do not edit it. " +
		"It suggests the project's entries, modules and secrets, and each module's parameters under with."
	defs := root["definitions"].(schemaNode)
	entry := defs["entry"].(schemaNode)
	props := entry["properties"].(schemaNode)

	var tokens, placeholders []string
	for _, name := range secrets {
		tokens = append(tokens, "$secret."+name)
		placeholders = append(placeholders, "$secret."+name+".placeholder")
	}
	props["from"] = suggest(props["from"], m.ModuleNames())
	http := props["http"].(schemaNode)["properties"].(schemaNode)
	http["token"] = suggest(http["token"], tokens)
	git := props["git"].(schemaNode)["properties"].(schemaNode)
	git["placeholder"] = suggest(git["placeholder"], placeholders)
	env := props["env"].(schemaNode)
	env["additionalProperties"] = suggest(env["additionalProperties"], placeholders)

	// Each module's parameters, and an entry whose from names the module gets them.
	var byFrom []any
	for _, name := range m.ModuleNames() {
		module := m.result.registry[strings.TrimPrefix(name, "module.")]
		defs["with."+module.name] = withSchema(module)
		byFrom = append(byFrom, schemaNode{
			"if":   schemaNode{"properties": schemaNode{"from": schemaNode{"const": name}}, "required": []any{"from"}},
			"then": schemaNode{"properties": schemaNode{"with": schemaNode{"$ref": "#/definitions/with." + module.name}}},
		})
	}
	entry["allOf"] = byFrom

	// The project's entries by name, each with its module's parameters, at the top of a file and
	// in an instance's section.
	services := root["properties"].(schemaNode)["services"].(schemaNode)
	top := services["additionalProperties"].(schemaNode)["allOf"].([]any)
	named, inInstance := schemaNode{}, schemaNode{}
	for _, e := range m.result.entries {
		with := []any{}
		if e.from != nil {
			if module := m.result.registry[strings.TrimPrefix(e.from.data.(string), "module.")]; module != nil {
				with = append(with, schemaNode{"properties": schemaNode{"with": schemaNode{
					"$ref": "#/definitions/with." + module.name}}})
			}
		}
		named[e.name] = schemaNode{"allOf": append(slices.Clone(top), with...)}
		inInstance[e.name] = schemaNode{"allOf": append([]any{schemaNode{"$ref": "#/definitions/entry"}}, with...)}
	}
	services["properties"] = named
	instanceServices := defs["instance"].(schemaNode)["properties"].(schemaNode)["services"].(schemaNode)
	instanceServices["properties"] = inInstance
	return encodeOrdered(root)
}

// suggest returns a rule with names to suggest beside it: editors complete the names, and a value
// that the rule accepts is still accepted.
func suggest(rule any, names []string) any {
	if len(names) == 0 {
		return rule
	}
	values := make([]any, len(names))
	for i, name := range names {
		values[i] = name
	}
	return schemaNode{"anyOf": []any{schemaNode{"enum": values}, rule}}
}

// jsonTypes are the JSON types of a module's parameter types.
var jsonTypes = map[string]string{"string": "string", "integer": "integer", "boolean": "boolean", "list": "array"}

// withSchema returns the schema of a module's parameters under with.
func withSchema(m *module) schemaNode {
	params := schemaNode{}
	if m.params != nil {
		for _, name := range m.params.keys {
			p, _ := m.params.get(name).dataTable()
			if p == nil {
				continue
			}
			param := schemaNode{"type": jsonTypes[p.stringAt("type")]}
			description := p.stringAt("description")
			if d := p.get("default"); d != nil && d.data != nil {
				description = strings.TrimSpace(description + fmt.Sprintf(" Default: %v.", d.data))
			}
			if description != "" {
				param["description"] = description
			}
			params[name] = param
		}
		params[orderKey] = slices.Clone(m.params.keys)
	}
	return schemaNode{
		"description":          "The parameters of module." + m.name + ".",
		"type":                 []any{"object", "null"},
		"additionalProperties": false,
		"properties":           params,
	}
}

// encodeOrdered writes a decoded schema as JSON with two spaces for each level, each object's keys
// in their order, and the keys that it did not have after them, sorted.
func encodeOrdered(v any) ([]byte, error) {
	var b bytes.Buffer
	if err := writeOrdered(&b, v, ""); err != nil {
		return nil, err
	}
	b.WriteString("\n")
	return b.Bytes(), nil
}

// writeOrdered writes one value of encodeOrdered at an indent.
func writeOrdered(b *bytes.Buffer, v any, indent string) error {
	switch x := v.(type) {
	case schemaNode:
		keys := slices.DeleteFunc(slices.Clone(ordered(x)), func(k string) bool { _, ok := x[k]; return !ok })
		var added []string
		for k := range x {
			if k != orderKey && !slices.Contains(keys, k) {
				added = append(added, k)
			}
		}
		slices.Sort(added)
		keys = append(keys, added...)
		if len(keys) == 0 {
			b.WriteString("{}")
			return nil
		}
		b.WriteString("{\n")
		for i, k := range keys {
			name, err := marshal(k)
			if err != nil {
				return err
			}
			b.WriteString(indent + "  " + string(name) + ": ")
			if err := writeOrdered(b, x[k], indent+"  "); err != nil {
				return err
			}
			if i < len(keys)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent + "}")
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return nil
		}
		b.WriteString("[\n")
		for i, item := range x {
			b.WriteString(indent + "  ")
			if err := writeOrdered(b, item, indent+"  "); err != nil {
				return err
			}
			if i < len(x)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent + "]")
	default:
		data, err := marshal(x)
		if err != nil {
			return err
		}
		b.Write(data)
	}
	return nil
}

// marshal writes a text, a number or a boolean as JSON, with <, > and & as they are.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// WriteProjectSchema writes the project's own schema to the caspian folder of its setup
// repository, dir, when it differs from the file there and the folder exists.
func (m *Merged) WriteProjectSchema(dir string, secrets []string) error {
	content, err := m.ProjectSchema(secrets)
	if err != nil {
		return err
	}
	// A project without a caspian folder gets none: the schema is for editors and makes no folder.
	if _, err := os.Stat(filepath.Join(dir, CaspianFolder)); err != nil {
		return nil
	}
	path := filepath.Join(dir, CaspianFolder, ProjectSchemaFile)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, content) {
		return nil
	}
	return state.WriteFile(path, content, 0o644)
}
