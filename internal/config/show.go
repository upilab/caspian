// Printing the configuration for `caspian config show`.
//
// config show prints the built configuration as YAML, each value with the file or the module it
// comes from, and the VM gets the same text. config show --raw prints each entry's parts in the
// order Caspian applies them.
//
// Key responsibilities:
//
//   - Values: an origin comment after each value; a list on one line when its items share an
//     origin and fit, one item per line otherwise.
//   - Text: quotes where the file had them or where the plain text would read as something
//     else; host paths with ~ for the home.
//   - After the entries: the entries that are off and the modules that no entry uses.

package config

import (
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// commentColumn is where config show starts the origin comment after a value.
const commentColumn = 49

// printer writes YAML with an origin comment after each value.
type printer struct {
	m   *Merged
	out strings.Builder
	// comments is false for text without origins, as in --raw's parts.
	comments bool
}

// line writes one line at an indent, with its comment.
func (p *printer) line(indent int, text, comment string) {
	s := strings.Repeat(" ", indent) + text
	if comment != "" && p.comments {
		s += strings.Repeat(" ", max(commentColumn-len([]rune(s)), 2)) + "# " + comment
	}
	p.out.WriteString(strings.TrimRight(s, " ") + "\n")
}

// shortPaths writes a path, or the host side of a mount, under the home
// folder with "~".
func (m *Merged) shortPaths(text string) string {
	if host, guest, ok := strings.Cut(text, ":"); ok && strings.HasPrefix(guest, "/") {
		return m.home.Short(host) + ":" + guest
	}
	return m.home.Short(text)
}

// comment returns the comment for a value: its origin and its note.
func comment(v *value) string {
	if v.note == "" {
		return v.origin
	}
	return v.origin + " " + v.note
}

// simpleKey is a key that needs no quotes.
var simpleKey = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// yamlKey writes a key, in quotes when it needs them.
func yamlKey(key string) string {
	if simpleKey.MatchString(key) {
		return key
	}
	return strconv.Quote(key)
}

// yamlScalar writes a value: in quotes when the file had them, or when the
// plain text would read as something else.
func (p *printer) yamlScalar(v *value, flow bool) string {
	switch x := v.data.(type) {
	case nil:
		return "null"
	case string:
		text := p.m.shortPaths(x)
		if v.quoted || !plainSafe(text, flow) {
			return strconv.Quote(text)
		}
		return text
	}
	return fmt.Sprint(v.data)
}

// plainSafe reports whether a text without quotes reads back as the same
// text.
func plainSafe(text string, flow bool) bool {
	doc := "k: " + text + "\n"
	if flow {
		doc = "k: [" + text + "]\n"
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(doc), &root); err != nil || len(root.Content) == 0 {
		return false
	}
	node := root.Content[0].Content[1]
	if flow {
		if len(node.Content) != 1 {
			return false
		}
		node = node.Content[0]
	}
	return node.Kind == yaml.ScalarNode && node.ShortTag() == "!!str" && node.Value == text &&
		node.LineComment == "" && root.Content[0].Content[1].LineComment == ""
}

// table writes a table's keys.
func (p *printer) table(t *table, indent int) {
	for _, key := range t.keys {
		p.value(yamlKey(key), t.values[key], indent, "")
	}
}

// value writes one key and its value. head is a comment for a section's own
// line.
func (p *printer) value(key string, v *value, indent int, head string) {
	switch x := v.data.(type) {
	case *table:
		p.line(indent, key+":", head)
		p.table(x, indent+2)
	case *list:
		p.list(key, x, indent)
	default:
		p.line(indent, key+": "+p.yamlScalar(v, false), comment(v))
	}
}

// list writes a list: on one line when its items share an origin and fit,
// and one item per line otherwise, each with its origin.
func (p *printer) list(key string, l *list, indent int) {
	if len(l.items) == 0 {
		p.line(indent, key+": []", "")
		return
	}
	same := true
	var texts []string
	for _, item := range l.items {
		if _, isTable := item.data.(*table); isTable || comment(item) != comment(l.items[0]) {
			same = false
			break
		}
		texts = append(texts, p.yamlScalar(item, true))
	}
	limit := commentColumn - 1
	if !p.comments {
		limit = 100
	}
	if flow := key + ": [" + strings.Join(texts, ", ") + "]"; same && indent+len([]rune(flow)) < limit {
		p.line(indent, flow, comment(l.items[0]))
		return
	}
	p.line(indent, key+":", "")
	for _, item := range l.items {
		p.line(indent+2, "- "+p.yamlScalar(item, false), comment(item))
	}
}

// fullName names the configuration in config show's first line:
// org.project, and the instance when there is one.
func (m *Merged) fullName() string {
	name := m.Config.Org + "." + m.Config.Project.Name
	if m.Instance != "" {
		name += "." + m.Instance
	}
	return name
}

// layerTitles returns the titles of the layers that hold values.
func (r *buildResult) layerTitles() []string {
	var titles []string
	for _, f := range r.layers {
		if len(f.data.keys) > 0 {
			titles = append(titles, f.title)
		}
	}
	return titles
}

// Show prints a YAML configuration, as `caspian config show` does: the
// layers, then every value with the file or the module it comes from, then
// the entries that are off and the modules that no entry uses.
func (m *Merged) Show(w io.Writer) error {
	r := m.result
	p := &printer{m: m, comments: true}
	fmt.Fprintf(&p.out, "# %s — layers, most general first:\n", m.fullName())
	for _, title := range r.layerTitles() {
		fmt.Fprintf(&p.out, "#   %s\n", title)
	}
	for _, key := range []string{"project", "system", "user", "resources", "build", "mounts", "agents"} {
		if v := r.general.get(key); v != nil {
			p.out.WriteString("\n")
			p.value(key, v, 0, "")
		}
	}
	p.out.WriteString("\nservices:\n")
	var off []*entry
	first := true
	for _, e := range r.entries {
		if e.off != "" {
			off = append(off, e)
			continue
		}
		if !first {
			p.out.WriteString("\n")
		}
		first = false
		head := ""
		if e.from != nil {
			head = e.from.data.(string)
		}
		p.value(yamlKey(e.name), &value{data: e.built}, 2, head)
	}
	if len(off) > 0 {
		p.out.WriteString("\n# Entries that are off:\n")
		for _, e := range off {
			fmt.Fprintf(&p.out, "#   %-18s %s\n", e.name, e.off)
		}
	}
	if len(r.unused) > 0 {
		p.out.WriteString("\n# Modules that no entry uses (`from: module.<name>`):\n")
		for _, module := range r.unused {
			fmt.Fprintf(&p.out, "#   %-32s %s\n", "module."+module.name, module.source)
		}
	}
	_, err := io.WriteString(w, p.out.String())
	return err
}

// ShowRaw prints each entry's parts in the order Caspian applies them, before
// it builds them, as `caspian config show --raw` does: nothing is merged, so
// every <list>_remove and every false is still there.
func (m *Merged) ShowRaw(w io.Writer) error {
	p := &printer{m: m, comments: true}
	fmt.Fprintf(&p.out, "# %s — the entries before Caspian builds them. Caspian builds each entry on its own,\n",
		m.fullName())
	p.out.WriteString("# from its parts in this order: the module's output, then what each layer wrote.\n\nservices:\n")
	plain := &printer{m: m}
	writePart := func(source string, t *table) {
		p.line(6, "- source: "+source, "")
		plain.out.Reset()
		plain.table(t, 8)
		p.out.WriteString(plain.out.String())
	}
	for i, e := range m.result.entries {
		if i > 0 {
			p.out.WriteString("\n")
		}
		if e.off != "" {
			p.line(2, yamlKey(e.name)+": false", e.off)
			continue
		}
		p.line(2, yamlKey(e.name)+":", "")
		if e.from != nil {
			p.line(4, "from: "+e.from.data.(string), e.from.origin)
			if len(e.with.keys) > 0 {
				p.line(4, "with:", "")
				p.table(e.with, 6)
			}
		}
		p.line(4, "parts:", "")
		if e.rendered != nil {
			writePart(e.from.data.(string), e.rendered)
		}
		for _, part := range e.parts {
			writePart(part.origin, part.data)
		}
	}
	_, err := io.WriteString(w, p.out.String())
	return err
}
