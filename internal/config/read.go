// Reading one YAML file of the configuration.
//
// A file's YAML becomes a tree of values, each with its origin and its line, once it passes the
// rules that keep a file meaning what it seems to mean, and is checked against the schema of its
// kind.
//
// Key responsibilities:
//
//   - YAML rules: one document, no key written twice, no anchors, aliases, merge keys or tags,
//     and only plain integers; the parser's two least clear messages get what to do.
//   - Tree: scalars become strings, integers and booleans, with their line and whether the file
//     quoted them; a key with nothing after it holds nil, which changes nothing.
//   - Schema: the schema of the file's kind, with one problem per line, each naming its key and
//     its line.

package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	schemakind "github.com/santhosh-tekuri/jsonschema/v6/kind"
	"go.yaml.in/yaml/v3"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"caspian/schema"
)

// kind says which layer of the configuration a file is; some keys belong to
// one kind only.
type kind int

// The kinds of configuration files.
const (
	kindDefaults kind = iota // defaults.yaml, built in
	kindHost                 // host.yaml's user, this machine's developer
	kindOrg                  // org.yaml, or a file that a layer includes
	kindProject              // caspian.yaml or a file beside it in the setup repository
	kindInstance             // an instance's section of one of the project's files
)

// file is one configuration file, read and checked.
type file struct {
	// path is where the file is, or the name of a built-in one
	// ("defaults.yaml").
	path string
	// title is how config show lists it among the layers.
	title string
	// origin is how config show names it after each value it set.
	origin string
	// kind is the file's layer.
	kind kind
	// dir is the folder that relative paths in the file are relative to.
	dir string
	// data holds the file's values, without include.
	data *table
}

// messages writes the schema's messages in English.
var messages = message.NewPrinter(language.English)

// homeExpander turns "~/" into the user's home folder.
type homeExpander interface {
	Expand(path string) string
}

// resolvePath resolves one path written in a file in dir: "~/" is the home
// folder and a relative path is relative to dir.
func resolvePath(path, dir string, home homeExpander) string {
	path = home.Expand(path)
	if filepath.IsAbs(path) || dir == "" {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

// compiledSchema is the schema of every configuration file, compiled the
// first time it checks a file: compiling the schemas at start took 5 ms on the
// test machine, which every command paid, the ones that read no file too.
var compiledSchema = sync.OnceValue(func() *jsonschema.Schema {
	return mustCompile("caspian.schema.json", schema.Caspian)
})

// mustCompile compiles a schema built into the binary; a failure is a bug. The
// schema's name is an absolute URL, since the library makes a relative name
// absolute with the current folder, which fails in a folder that was removed.
func mustCompile(name string, data []byte) *jsonschema.Schema {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		panic(err)
	}
	url := "caspian:///schema/" + name
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(url, doc); err != nil {
		panic(err)
	}
	return compiler.MustCompile(url)
}

// plainInteger is the only form of number the configuration uses.
var plainInteger = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

// readYAML reads the YAML text of one file into a table of values that all
// carry origin. A file without values gives an empty table.
func readYAML(content []byte, origin string) (*table, error) {
	root, err := parseYAML(content)
	if err != nil {
		return nil, err
	}
	if root == nil {
		return newTable(), nil
	}
	return yamlValue(root, origin).data.(*table), nil
}

// parseYAML parses one document and applies the YAML rules. It returns nil
// for a file without values.
func parseYAML(content []byte) (*yaml.Node, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	var doc yaml.Node
	if err := decoder.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, explainYAML(err)
	}
	var second yaml.Node
	if err := decoder.Decode(&second); !errors.Is(err, io.EOF) {
		return nil, errors.New("the file holds a second document after ---; a configuration file is one document")
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.ShortTag() == "!!null" {
		return nil, nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("line %d: the file must start with a key, such as `services`", root.Line)
	}
	if err := checkYAML(root); err != nil {
		return nil, err
	}
	return root, nil
}

// explainYAML adds what to do to the parser's two least clear messages.
func explainYAML(err error) error {
	text := strings.TrimPrefix(err.Error(), "yaml: ")
	switch {
	case strings.Contains(text, "did not find expected alphabetic or numeric character"):
		return fmt.Errorf("%s: a value that starts with * needs quotes, such as \"*.example.org\"", text)
	case strings.Contains(text, "found character that cannot start any token"):
		return fmt.Errorf("%s: indent with spaces, and put a value that starts with @, %% or ` in quotes", text)
	}
	return errors.New(text)
}

// checkYAML applies the YAML rules to a node and everything in it.
func checkYAML(n *yaml.Node) error {
	switch {
	case n.Anchor != "":
		// An alias (*name) needs an anchor before it, so this refuses both.
		return fmt.Errorf("line %d: anchors (&%s) and aliases are not used; write the value again", n.Line, n.Anchor)
	case n.Style&yaml.TaggedStyle != 0:
		return fmt.Errorf("line %d: tags (%s) are not used", n.Line, n.Tag)
	}
	if n.Kind == yaml.ScalarNode {
		switch n.ShortTag() {
		case "!!str", "!!null", "!!bool":
		case "!!int":
			if !plainInteger.MatchString(n.Value) {
				return fmt.Errorf("line %d: write %s as a plain number, or in quotes if it is text", n.Line, n.Value)
			}
		default:
			return fmt.Errorf("line %d: %s reads as a %s, which the configuration does not use; put it in quotes",
				n.Line, n.Value, strings.TrimPrefix(n.ShortTag(), "!!"))
		}
	}
	if n.Kind == yaml.MappingNode {
		seen := map[string]int{}
		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.ShortTag() == "!!merge" {
				return fmt.Errorf("line %d: merge keys (<<) are not used", key.Line)
			}
			if key.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: a key must be a plain name", key.Line)
			}
			if first, ok := seen[key.Value]; ok {
				return fmt.Errorf("line %d: the key %s is written twice (first on line %d)", key.Line, key.Value, first)
			}
			seen[key.Value] = key.Line
		}
	}
	for _, child := range n.Content {
		if err := checkYAML(child); err != nil {
			return err
		}
	}
	return nil
}

// yamlValue turns a checked node into a value with its origin and line. A
// mapping's values take the line of their key.
func yamlValue(n *yaml.Node, origin string) *value {
	switch n.Kind {
	case yaml.MappingNode:
		t := newTable()
		for i := 0; i < len(n.Content); i += 2 {
			v := yamlValue(n.Content[i+1], origin)
			v.line = n.Content[i].Line
			t.set(n.Content[i].Value, v)
		}
		return &value{data: t, origin: origin, line: n.Line}
	case yaml.SequenceNode:
		l := &list{}
		for _, child := range n.Content {
			l.items = append(l.items, yamlValue(child, origin))
		}
		return &value{data: l, origin: origin, line: n.Line}
	}
	v := &value{origin: origin, line: n.Line, quoted: n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0}
	switch n.ShortTag() {
	case "!!null":
	case "!!bool":
		v.data = n.Value == "true"
	case "!!int":
		v.data, _ = strconv.ParseInt(n.Value, 10, 64)
	default:
		v.data = n.Value
	}
	return v
}

// plain turns a value into what the JSON Schema library checks. A key with
// nothing after it changes nothing, so the schema does not see it, except an
// instance's name under instances, which declares the instance.
func plain(v *value) any {
	return plainUnder(v, "")
}

// plainUnder turns a value into plain values; parent is the key that holds it.
func plainUnder(v *value, parent string) any {
	switch x := v.data.(type) {
	case *table:
		out := map[string]any{}
		for _, key := range x.keys {
			if x.values[key].data == nil && parent != "instances" {
				continue
			}
			out[key] = plainUnder(x.values[key], key)
		}
		return out
	case *list:
		out := make([]any, 0, len(x.items))
		for _, item := range x.items {
			out = append(out, plainUnder(item, ""))
		}
		return out
	}
	return v.data
}

// validate checks a file's values against the schema and returns its
// problems, one per line, each with the key and the line it concerns. The
// schema serves every kind of file; the checks below refuse in a file what
// belongs to another kind.
func validate(t *table) error {
	encoded, err := json.Marshal(plain(&value{data: t}))
	if err != nil {
		return err
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	err = compiledSchema().Validate(instance)
	var invalid *jsonschema.ValidationError
	if !errors.As(err, &invalid) {
		return err
	}
	var problems []string
	collectProblems(invalid, nil, t, &problems, decodedSchema())
	slices.Sort(problems)
	return errors.New(strings.Join(slices.Compact(problems), "; "))
}

// configFileKeys refuses in a configuration file what belongs to another kind
// of file: a secret, a module, and host.yaml's limits and paths. The schema
// accepts them, since it serves every kind; it has checked the file first.
func configFileKeys(t *table) error {
	for _, key := range []string{"limits", "paths"} {
		if t.get(key) != nil {
			return fmt.Errorf("line %d: %s: only ~/.caspian/host.yaml sets it", lineAt(t, []string{key}), key)
		}
	}
	for _, s := range []struct{ section, where string }{
		{"secrets", "a secret goes in a file of a secrets folder, which secrets.include names; " +
			"`caspian secret set <org> <name>` writes it"},
		{"modules", "a module goes in a file of a modules folder, which modules.include names"},
	} {
		section, ok := t.get(s.section).dataTable()
		if !ok {
			continue
		}
		for _, key := range section.keys {
			if key != "include" {
				return fmt.Errorf("line %d: %s.%s: %s", lineAt(t, []string{s.section, key}), s.section, key, s.where)
			}
		}
	}
	return nil
}

// modulesFileKeys refuses in a file of a modules folder anything but modules
// by name.
func modulesFileKeys(t *table) error {
	if err := onlyKeys(t, "a modules file holds modules by name, under modules", "modules"); err != nil {
		return err
	}
	if section, ok := t.get("modules").dataTable(); ok && section.get("include") != nil {
		return fmt.Errorf("line %d: modules.include: a modules file holds modules by name; the folders of "+
			"modules files go in a configuration file, such as org.yaml", lineAt(t, []string{"modules", "include"}))
	}
	return nil
}

// hostFileKeys refuses in host.yaml anything but this machine's limits and
// paths, and its developer's name and email.
func hostFileKeys(t *table) error {
	return onlyKeys(t, "host.yaml holds this machine's limits and paths and its developer's user only",
		"limits", "paths", "user")
}

// onlyKeys refuses a key at the top of a file that is not one of keys, and
// says why.
func onlyKeys(t *table, why string, keys ...string) error {
	for _, key := range t.keys {
		if !slices.Contains(keys, key) {
			return fmt.Errorf("line %d: %s: %s", lineAt(t, []string{key}), key, why)
		}
	}
	return nil
}

// collectProblems gathers the innermost causes of a validation error, as
// "line N: key: problem". parent is the location of the error that holds e.
// A key's name is checked as a value of its own, without a location, so its
// problem names the section and the key instead; an unknown key gets a
// problem of its own, at its own line.
func collectProblems(e *jsonschema.ValidationError, parent []string, t *table, problems *[]string, root schemaNode) {
	location := e.InstanceLocation
	k, nameProblem := e.ErrorKind.(*schemakind.PropertyNames)
	if nameProblem {
		location = sectionOf(t, parent, len(location), k.Property)
	}
	where := strings.Join(location, ".")
	if where == "" {
		where = "file"
	}
	if nameProblem {
		var reasons []string
		leafReasons(e, &reasons, root)
		// Each reason names the key, such as "1A" is not a variable's name.
		problem := where + ": " + strings.Join(reasons, "; ")
		if line := lineAt(t, append(slices.Clone(location), k.Property)); line > 0 {
			problem = fmt.Sprintf("line %d: %s", line, problem)
		}
		*problems = append(*problems, problem)
		return
	}
	if k, ok := e.ErrorKind.(*schemakind.AdditionalProperties); ok {
		for _, key := range k.Properties {
			problem := unknownKey(location, key, schemaAt(root, e.SchemaURL), root)
			if line := lineAt(t, append(slices.Clone(location), key)); line > 0 {
				problem = fmt.Sprintf("line %d: %s", line, problem)
			}
			*problems = append(*problems, problem)
		}
		return
	}
	if len(e.Causes) > 0 {
		for _, cause := range e.Causes {
			collectProblems(cause, location, t, problems, root)
		}
		return
	}
	problem := where + ": " + plainProblem(e, root)
	// A value that must name a secret may be a token pasted in its place,
	// so its message never shows it.
	if p, ok := e.ErrorKind.(*schemakind.Pattern); ok && strings.HasPrefix(p.Want, `^\$secret\.`) {
		form := "$secret.<name>"
		if strings.HasSuffix(p.Want, `\.placeholder$`) {
			form += ".placeholder"
		}
		problem = where + ": must name a secret, such as " + form + "; the token itself goes in a secrets " +
			"file, which `caspian secret set` writes"
	}
	if line := lineAt(t, location); line > 0 {
		problem = fmt.Sprintf("line %d: %s", line, problem)
	}
	*problems = append(*problems, problem)
}

// sectionOf returns the location of the section that holds a key whose name
// the schema refuses, depth keys deep. The schema library (v6.0.3) keeps the
// location of such an error in a buffer that it goes on using, so a later
// check can overwrite it; the location of the error that holds it is a copy.
// So the section is found again in the tree: below parent, the first section
// at that depth that has the key.
func sectionOf(t *table, parent []string, depth int, key string) []string {
	start := &value{data: t}
	if len(parent) > 0 {
		start = nil
		if v, ok := valueAt(t, parent); ok {
			start = v
		}
	}
	var found []string
	var walk func(v *value, path []string)
	walk = func(v *value, path []string) {
		if found != nil || v == nil {
			return
		}
		x, ok := v.data.(*table)
		if !ok {
			return
		}
		if len(path) == depth {
			if x.get(key) != nil {
				found = path
			}
			return
		}
		for _, name := range x.keys {
			walk(x.values[name], append(slices.Clone(path), name))
		}
	}
	walk(start, slices.Clone(parent))
	if found == nil {
		return parent
	}
	return found
}

// valueAt returns the value at a location of the schema library, keys of
// tables and indexes of lists.
func valueAt(t *table, location []string) (*value, bool) {
	v := &value{data: t}
	for _, step := range location {
		switch x := v.data.(type) {
		case *table:
			v = x.get(step)
		case *list:
			i, err := strconv.Atoi(step)
			if err != nil || i >= len(x.items) {
				return nil, false
			}
			v = x.items[i]
		default:
			return nil, false
		}
		if v == nil {
			return nil, false
		}
	}
	return v, true
}

// leafReasons gathers the messages of an error's innermost causes.
func leafReasons(e *jsonschema.ValidationError, reasons *[]string, root schemaNode) {
	if len(e.Causes) == 0 {
		*reasons = append(*reasons, plainProblem(e, root))
		return
	}
	for _, cause := range e.Causes {
		leafReasons(cause, reasons, root)
	}
}

// lineAt returns the line of the value at a location of the schema library:
// keys of tables and indexes of lists.
func lineAt(t *table, location []string) int {
	v := &value{data: t}
	line := 0
	for _, step := range location {
		switch x := v.data.(type) {
		case *table:
			v = x.get(step)
		case *list:
			i, err := strconv.Atoi(step)
			if err != nil || i >= len(x.items) {
				return line
			}
			v = x.items[i]
		default:
			return line
		}
		if v == nil {
			return line
		}
		line = v.line
	}
	return line
}
