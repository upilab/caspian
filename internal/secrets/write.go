// Writing and removing secrets for `caspian secret set` and `secret rm`.
//
// A secret set this way gets a file of its own, <name>.yaml, with mode 0600 in a 0700 folder, so
// removing it never touches a file the developer wrote by hand.
//
// Key responsibilities:
//
//   - Set: writes a secret and its placeholder, replacing what was set before, and refuses a
//     secret another file of the folder defines.
//   - Remove: deletes a secret's own file, and refuses one in a file with other content.

package secrets

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"

	"caspian/internal/config"
	"caspian/internal/state"
)

// schemaLine is the first line of a secrets file that `caspian secret set`
// writes, in an org's secrets folder: the schema that editors check it with,
// relative to the folder.
const schemaLine = "# yaml-language-server: $schema=../../../schema/caspian.schema.json"

// Set writes a secret and its placeholder to <folder>/<name>.yaml (mode
// 0600, the folder 0700), replacing what was set before. A secret defined in
// another file of the folder is refused, as it would then be defined twice,
// and so is a placeholder another secret of the folder has.
func Set(folder, name, value, placeholder string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("secret name %q: use letters, digits, - and _", name)
	}
	if value == "" {
		return errors.New("a secret needs a value")
	}
	if err := CheckPlaceholder(value, placeholder); err != nil {
		return err
	}
	path := filepath.Join(folder, name+".yaml")
	store, err := Load([]Folder{{Path: folder}})
	if err != nil {
		return err
	}
	for _, other := range store.Secrets {
		switch {
		case other.Name == name && other.File != path:
			return fmt.Errorf("secret %s is already defined in %s; change it there", name, other.File)
		case other.Name != name && other.Placeholder == placeholder:
			return fmt.Errorf("secret %s already has the placeholder %s; choose another", other.Name, placeholder)
		}
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	content, err := secretFile(name, value, placeholder)
	if err != nil {
		return err
	}
	return state.WriteFile(path, content, 0o600)
}

// secretFile returns the YAML of a file that holds one secret, after its
// schema and the line that says which version wrote it, with the value and
// the placeholder in double quotes, so that they always read back as the same
// text.
func secretFile(name, value, placeholder string) ([]byte, error) {
	text := func(s string) *yaml.Node {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s, Style: yaml.DoubleQuotedStyle}
	}
	secret := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		text("value"), text(value), text("placeholder"), text(placeholder)}}
	for _, key := range []*yaml.Node{secret.Content[0], secret.Content[2]} {
		key.Style = 0
	}
	key := &yaml.Node{Kind: yaml.ScalarNode, Value: name}
	doc := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Value: "secrets"},
		{Kind: yaml.MappingNode, Content: []*yaml.Node{key, secret}},
	}}
	var content bytes.Buffer
	content.WriteString(schemaLine + "\n# " + config.GeneratedLine() + " by `caspian secret set`\n")
	encoder := yaml.NewEncoder(&content)
	encoder.SetIndent(2)
	if err := encoder.Encode(doc); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return content.Bytes(), nil
}

// Remove deletes a secret that `caspian secret set` wrote, <name>.yaml. A
// secret in a file with other content is refused, because removing it would
// rewrite a file the developer wrote by hand.
func Remove(folder, name string) error {
	path := filepath.Join(folder, name+".yaml")
	f, err := parse(path)
	if errors.Is(err, fs.ErrNotExist) {
		store, err := Load([]Folder{{Path: folder}})
		if err != nil {
			return err
		}
		if other, ok := store.Find(name); ok {
			return fmt.Errorf("secret %s is in %s with other content; remove it from that file by hand", name,
				other.File)
		}
		return fmt.Errorf("secret %s does not exist in %s", name, folder)
	}
	if err != nil {
		return err
	}
	if _, ok := f.Secret[name]; !ok || len(f.Secret) != 1 {
		return fmt.Errorf("%s holds other secrets; remove %s from it by hand", path, name)
	}
	return os.Remove(path)
}
