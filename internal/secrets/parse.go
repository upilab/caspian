// Reading a secrets file.
//
// A secrets file holds one key, secrets, with each secret by name: its value and its
// placeholder. No message about the file ever shows a value: the parser's own messages can quote
// the text around a mistake, so only the line is reported.
//
// Key responsibilities:
//
//   - Parsing: one document whose only key is secrets, each secret with a value and an optional
//     placeholder, both texts; no anchors, aliases or tags.
//   - Messages: the file and the line, never the parser's text or a value.

package secrets

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"

	"go.yaml.in/yaml/v3"
)

// yamlLine finds the line in a YAML parser's message.
var yamlLine = regexp.MustCompile(`line (\d+)`)

// parse reads a secrets file and checks that it holds nothing but
// secrets, each with a value, and a placeholder that may stand in for it.
func parse(path string) (*file, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	if err := decoder.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return &file{}, nil
		}
		where := "the file"
		if m := yamlLine.FindStringSubmatch(err.Error()); m != nil {
			where = "line " + m[1]
		}
		return nil, fmt.Errorf("%s: %s is not valid YAML (the parser's message is not shown, as it could "+
			"contain the secret)", path, where)
	}
	var second yaml.Node
	if err := decoder.Decode(&second); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: the file holds a second document; a secrets file is one document", path)
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode || len(root.Content) != 2 || root.Content[0].Value != "secrets" ||
		root.Content[1].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: line %d: a secrets file holds only secrets:, with each secret's value and "+
			"placeholder", path, root.Line)
	}
	f := &file{Secret: map[string]entry{}}
	secrets := root.Content[1]
	for i := 0; i < len(secrets.Content); i += 2 {
		name := secrets.Content[i].Value
		e, err := yamlEntry(path, name, secrets.Content[i+1])
		if err != nil {
			return nil, err
		}
		if _, twice := f.Secret[name]; twice {
			return nil, fmt.Errorf("%s: line %d: secret %s is written twice", path, secrets.Content[i].Line, name)
		}
		f.Secret[name] = e
	}
	return f, checkEntries(path, f)
}

// yamlEntry reads one secret: a mapping with value and placeholder, both
// texts written as they are, with no anchor, alias or tag.
func yamlEntry(path, name string, n *yaml.Node) (entry, error) {
	if n.Kind != yaml.MappingNode {
		return entry{}, fmt.Errorf("%s: line %d: secret %s holds its value and placeholder", path, n.Line, name)
	}
	var e entry
	for i := 0; i < len(n.Content); i += 2 {
		key, v := n.Content[i], n.Content[i+1]
		if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!str" || v.Anchor != "" || v.Style&yaml.TaggedStyle != 0 {
			return entry{}, fmt.Errorf("%s: line %d: secret %s: %s must be a text; put it in quotes", path,
				key.Line, name, key.Value)
		}
		switch key.Value {
		case "value":
			e.Value = v.Value
		case "placeholder":
			e.Placeholder = v.Value
		default:
			return entry{}, fmt.Errorf("%s: line %d: secret %s: a secret has a value and a placeholder, not %s",
				path, key.Line, name, key.Value)
		}
	}
	return e, nil
}
