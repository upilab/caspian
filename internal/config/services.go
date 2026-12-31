// The service entries under services, and the modules that fill them.
//
// services holds named entries; a later layer changes an entry by its name, and a module fills
// one entry. Caspian builds each entry on its own: the module's output, rendered with the
// parameters as the last layer left them, then what each layer wrote for the entry, in layer order.
//
// Key responsibilities:
//
//   - Modules: the built-in modules files and those of the folders that modules.include names,
//     each module by name, a name that two files give refused.
//   - Entries: what each layer wrote for an entry, collected by name; false drops what the entry
//     had.
//   - Parameters: {{.<parameter>}} in values and keys, {{.name}} for the entry's name, defaults
//     that use other parameters, and a note on each value naming the file that set a parameter.
//   - Checks: what a finished entry needs, what two entries may not share, and the warnings, such
//     as a service host that no allow rule covers.

package config

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"caspian/internal/network"
)

// module is the body of one services entry, with parameters.
type module struct {
	// name is the module's key in its file, such as gitlab.api, and
	// description what the module says of itself.
	name        string
	description string
	// source says where it comes from, for config show: "built in" or a
	// file's path.
	source string
	// params holds each parameter's type and default, and output what the
	// module writes into its entry.
	params *table
	output *table
	when   *table // additional output keyed by boolean parameter, in declaration order
}

// entry is one named entry of services, as the layers left it.
type entry struct {
	name string
	// off names the layer that turned the entry off, or is "".
	off string
	// from is the module that fills the entry, or nil; with holds its
	// parameters as the layers set them, the last one winning.
	from *value
	with *table
	// parts are what the layers wrote for the entry, in layer order.
	parts []part
	// rendered is the module's output, kept for config show --raw, and
	// built the finished entry.
	rendered *table
	built    *table
}

// part is what one layer wrote for an entry, without from and with.
type part struct {
	origin string
	data   *table
}

// loadModules reads the modules of the built-in files and of the folders
// that modules.include names. A name that two files give is refused with
// both files named.
func (l *loader) loadModules(folders []string) (map[string]*module, error) {
	registry := map[string]*module{}
	entries, err := builtInModules.ReadDir("modules")
	if err != nil {
		panic(err) // the folder is built into the binary
	}
	for _, e := range entries {
		content, err := builtInModules.ReadFile("modules/" + e.Name())
		if err != nil {
			panic(err)
		}
		f := &file{path: e.Name(), title: "built-in modules/" + e.Name(), origin: "built in"}
		if err := l.addModules(f, content, registry); err != nil {
			return nil, err
		}
	}
	for _, folder := range folders {
		paths, err := filepath.Glob(filepath.Join(folder, "*.yaml"))
		if err != nil {
			return nil, err
		}
		slices.Sort(paths)
		for _, path := range paths {
			content, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			f := &file{path: path, title: l.origin(path), origin: l.home.Short(path)}
			if err := l.addModules(f, content, registry); err != nil {
				return nil, err
			}
		}
	}
	return registry, nil
}

// addModules reads one modules file into the registry.
func (l *loader) addModules(f *file, content []byte, registry map[string]*module) error {
	if err := l.parse(f, content, modulesFileKeys); err != nil {
		return err
	}
	modules, ok := f.data.get("modules").dataTable()
	if !ok {
		return nil
	}
	for _, name := range modules.keys {
		definition, _ := modules.values[name].dataTable()
		params, _ := definition.get("params").dataTable()
		output, _ := definition.get("config").dataTable()
		when, ok := definition.get("when").dataTable()
		if !ok {
			when = newTable()
		}
		for _, key := range when.keys {
			if params == nil || params.stringAt(key, "type") != "boolean" {
				return fmt.Errorf("%s: module.%s.when.%s needs a declared boolean parameter", f.title, name, key)
			}
		}
		m := &module{name: name, description: definition.stringAt("description"), source: f.origin,
			params: params, output: output, when: when}
		if other, ok := registry[name]; ok {
			return fmt.Errorf("module.%s is defined twice: %s and %s", name, other.source, m.source)
		}
		registry[name] = m
	}
	return nil
}

// moduleNames returns the names of the modules, as module.<name>, sorted.
func moduleNames(registry map[string]*module) []string {
	names := make([]string, 0, len(registry))
	for name := range registry {
		names = append(names, "module."+name)
	}
	sort.Strings(names)
	return names
}

// collectEntries adds one layer's services to the entries, which keep the
// order in which their names first appear.
func collectEntries(services *value, title string, entries map[string]*entry, order *[]string, warn func(string)) {
	t, ok := services.dataTable()
	if !ok {
		return
	}
	for _, name := range t.keys {
		v := t.values[name]
		e := entries[name]
		if e == nil {
			e = &entry{name: name, with: newTable()}
			entries[name] = e
			*order = append(*order, name)
		}
		switch x := v.data.(type) {
		case nil:
			// A name with nothing after it changes nothing.
		case bool:
			// false: what earlier layers gave the entry is gone, and a later
			// layer may define it again, from nothing. The schema refuses true.
			if e.off == "" && e.from == nil && len(e.parts) == 0 {
				warn(fmt.Sprintf("%s: services.%s: false: no earlier layer has this entry", title, name))
			}
			*e = entry{name: name, off: title, with: newTable()}
		case *table:
			e.off = ""
			if from := x.get("from"); from != nil {
				e.from = from
			}
			if with, ok := x.get("with").dataTable(); ok {
				for _, key := range with.keys {
					if with.values[key].data != nil {
						e.with.set(key, with.values[key])
					}
				}
			}
			if rest := withoutKeys(x, "from", "with"); len(rest.keys) > 0 {
				e.parts = append(e.parts, part{origin: title, data: rest})
			}
		}
	}
}

// placeholder is a parameter in a module: {{.host}}.
var placeholder = regexp.MustCompile(`\{\{\s*\.([a-z][a-z0-9_]*)\s*\}\}`)

// parameters resolves a module's parameters for one entry.
type parameters struct {
	module *module
	entry  *entry
	// values are the resolved parameters, and notes name, for each, the
	// files that set the value it has, directly or through another one.
	values map[string]*value
	notes  map[string][]string
}

// value returns a parameter's value: the entry's, or the module's default,
// which may use other parameters. chain holds the parameters being resolved,
// to refuse a default that leads back to itself.
func (p *parameters) value(name string, chain []string) (*value, error) {
	if v, ok := p.values[name]; ok {
		return v, nil
	}
	where := "services." + p.entry.name
	if slices.Contains(chain, name) {
		return nil, fmt.Errorf("%s: module.%s: the default of %s leads back to itself (%s)", where, p.module.name,
			name, strings.Join(append(chain, name), " -> "))
	}
	declared, ok := p.module.params.get(name).dataTable()
	if !ok {
		return nil, fmt.Errorf("%s: module.%s uses {{.%s}}, which is not one of its parameters", where,
			p.module.name, name)
	}
	var v *value
	if given := p.entry.with.get(name); given != nil {
		v = copyValue(given)
		p.notes[name] = []string{name + " from " + given.origin}
	} else if def := declared.get("default"); def != nil {
		v = copyValue(def)
		v.origin = "module." + p.module.name
	} else {
		return nil, fmt.Errorf("%s: module.%s needs a value for %s: set it under `with`", where, p.module.name, name)
	}
	if text, ok := v.data.(string); ok {
		inserted, used, err := p.insert(text, append(slices.Clone(chain), name))
		if err != nil {
			return nil, err
		}
		v.data = inserted
		for _, other := range used {
			p.notes[name] = append(p.notes[name], p.notes[other]...)
		}
	}
	p.values[name] = v
	return v, nil
}

// insert replaces every {{.parameter}} in a text and returns the parameters
// it used.
func (p *parameters) insert(text string, chain []string) (string, []string, error) {
	var used []string
	var failed error
	out := placeholder.ReplaceAllStringFunc(text, func(match string) string {
		name := placeholder.FindStringSubmatch(match)[1]
		v, err := p.value(name, chain)
		if err != nil {
			failed = err
			return match
		}
		if _, isList := v.data.(*list); isList {
			failed = fmt.Errorf("services.%s: module.%s: {{.%s}} is a list, so it must be a value on its own",
				p.entry.name, p.module.name, name)
			return match
		}
		used = append(used, name)
		return fmt.Sprint(v.data)
	})
	return out, used, failed
}

// note returns the note for a value that used some parameters: the files
// that set them, such as "(host from caspian.yaml)".
func (p *parameters) note(used []string) string {
	var notes []string
	for _, name := range used {
		notes = append(notes, p.notes[name]...)
	}
	notes = slices.Compact(notes)
	if len(notes) == 0 {
		return ""
	}
	return "(" + strings.Join(notes, ", ") + ")"
}

// renderModule applies enabled sections before any of the entry's own overrides.
func (p *parameters) renderModule(warn func(string)) (*value, error) {
	base, err := p.render(&value{data: p.module.output}, "")
	if err != nil {
		return nil, err
	}
	for _, key := range p.module.when.keys {
		flag, err := p.value(key, nil)
		if err != nil {
			return nil, err
		}
		enabled, ok := flag.data.(bool)
		if !ok {
			return nil, fmt.Errorf("services.%s: module.%s needs true or false for %s", p.entry.name, p.module.name, key)
		}
		if enabled {
			extra, err := p.render(p.module.when.get(key), key)
			if err != nil {
				return nil, err
			}
			mergeTables(base.data.(*table), extra.data.(*table), false, warn)
		}
	}
	return base, nil
}

// render substitutes parameters in values and keys. Include the condition's source in config show.
func (p *parameters) render(v *value, condition string) (*value, error) {
	origin := "module." + p.module.name
	switch x := v.data.(type) {
	case *table:
		out := newTable()
		for _, key := range x.keys {
			name, _, err := p.insert(key, nil)
			if err != nil {
				return nil, err
			}
			child, err := p.render(x.values[key], condition)
			if err != nil {
				return nil, err
			}
			out.set(name, child)
		}
		return &value{data: out, origin: origin}, nil
	case *list:
		out := &list{}
		for _, item := range x.items {
			child, err := p.render(item, condition)
			if err != nil {
				return nil, err
			}
			// A list parameter on its own gives its items.
			if items, ok := child.data.(*list); ok {
				out.items = append(out.items, items.items...)
				continue
			}
			out.items = append(out.items, child)
		}
		return &value{data: out, origin: origin}, nil
	case string:
		// A value that is one parameter and nothing else takes the
		// parameter's own type, so a list stays a list and a number a number.
		if match := placeholder.FindStringSubmatch(x); match != nil && match[0] == strings.TrimSpace(x) {
			given, err := p.value(match[1], nil)
			if err != nil {
				return nil, err
			}
			out := copyValue(given)
			out.origin, out.note, out.quoted = origin, p.note([]string{match[1], condition}), false
			setListOrigins(out, origin)
			return out, nil
		}
		text, used, err := p.insert(x, nil)
		if err != nil {
			return nil, err
		}
		// The module's quotes are there for {{...}}; the result needs them
		// only when its text does.
		return &value{data: text, origin: origin, note: p.note(append(used, condition)),
			quoted: v.quoted && len(used) == 0}, nil
	}
	out := copyValue(v)
	out.origin, out.note = origin, p.note([]string{condition})
	return out, nil
}

// setListOrigins gives the items of a list value one origin.
func setListOrigins(v *value, origin string) {
	if l, ok := v.data.(*list); ok {
		for _, item := range l.items {
			item.origin = origin
		}
	}
}

// buildEntry builds one entry: the module's output first, then what each
// layer wrote for the entry, in layer order. It returns the entry's problems.
func buildEntry(e *entry, registry map[string]*module, warn func(string)) []string {
	where := "services." + e.name
	built := newTable()
	if e.from == nil && len(e.with.keys) > 0 {
		first := e.with.values[e.with.keys[0]]
		return []string{fmt.Sprintf("%s: %s: with: sets a module's parameters, but no layer gives the entry a "+
			"from:; is the name mistyped?", first.origin, where)}
	}
	if e.from != nil {
		name := strings.TrimPrefix(e.from.data.(string), "module.")
		m := registry[name]
		if m == nil {
			return []string{fmt.Sprintf("%s: %s: there is no module.%s; the modules are %s", e.from.origin, where,
				name, strings.Join(moduleNames(registry), ", "))}
		}
		var problems []string
		for _, key := range e.with.keys {
			if m.params.get(key) == nil {
				params := "none"
				if m.params != nil && len(m.params.keys) > 0 {
					params = strings.Join(m.params.keys, ", ")
				}
				problems = append(problems, fmt.Sprintf("%s: %s: module.%s has no parameter %s; its parameters: %s",
					e.with.values[key].origin, where, name, key, params))
			}
		}
		if len(problems) > 0 {
			return problems
		}
		p := &parameters{module: m, entry: e, values: map[string]*value{
			"name": {data: e.name, origin: "the entry's name"}}, notes: map[string][]string{}}
		rendered, err := p.renderModule(warn)
		if err != nil {
			return []string{err.Error()}
		}
		e.rendered = rendered.data.(*table)
		built = copyValue(rendered).data.(*table)
	}
	for _, part := range e.parts {
		mergeTables(built, part.data, false, warn)
	}
	pruneEmpty(built)
	e.built = built
	return checkEntry(e)
}

// pruneEmpty removes the sections that hold nothing, such as a network whose
// only key removed an item.
func pruneEmpty(t *table) {
	for _, key := range slices.Clone(t.keys) {
		if sub, ok := t.values[key].dataTable(); ok {
			pruneEmpty(sub)
			if len(sub.keys) == 0 {
				delete(t.values, key)
				t.keys = slices.DeleteFunc(t.keys, func(k string) bool { return k == key })
			}
		}
	}
}

// entryOrigin names the file that first wrote an entry, for messages.
func (e *entry) origin() string {
	switch {
	case e.from != nil:
		return e.from.origin
	case len(e.parts) > 0:
		return e.parts[0].origin
	}
	return "configuration"
}

// checkEntry applies the rules that hold for a finished entry, which the
// schema of one file cannot check.
func checkEntry(e *entry) []string {
	where := e.origin() + ": services." + e.name
	b := e.built
	if len(b.keys) == 0 {
		return []string{where + ": the entry is empty; is the name mistyped?"}
	}
	var problems []string
	if http, ok := b.get("http").dataTable(); ok {
		if len(http.stringsAt("hosts")) == 0 {
			problems = append(problems, where+".http: needs hosts")
		}
		if http.stringAt("token") == "" {
			problems = append(problems, where+".http: needs a token, a $secret.<name> reference")
		}
		if http.stringsAt("allow") == nil {
			problems = append(problems, where+`.http.allow: set a list of "METHOD /path" rules or [] to disable token use`)
		}
	}
	if git, ok := b.get("git").dataTable(); ok {
		token := b.stringAt("http", "token")
		switch {
		case token == "":
			problems = append(problems, where+".git: needs an http in the same entry, whose token Git uses")
		case git.stringAt("placeholder") != token+placeholderSuffix:
			problems = append(problems, fmt.Sprintf("%s.git: placeholder must be %s%s, the entry's token's", where,
				token, placeholderSuffix))
		}
	}
	return problems
}

// checkTogether applies the rules that hold across entries: the VM gets all
// the entries together, so two entries may not set the same variable, port,
// name, tool or token. It also warns about a service host that no allow rule
// covers, since its token would never be used.
func checkTogether(built []*entry, warn func(string)) []string {
	var problems []string
	first := map[string]string{}
	once := func(what, name, entryName string) {
		// Names for machines ignore case, as in DNS; the rest do not.
		key := what + " " + name
		if what == "name" {
			key = what + " " + strings.ToLower(name)
		}
		if other, ok := first[key]; ok && other != entryName {
			problems = append(problems, fmt.Sprintf("services.%s and services.%s both set the %s %s", other,
				entryName, what, name))
			return
		}
		first[key] = entryName
	}
	// The rules are checked with the names for machines, as the host process
	// checks them when the instance starts: a plain rule may not name one.
	names := map[string]netip.Addr{}
	for _, e := range built {
		if hosts, ok := e.built.lookup("network", "hosts").dataTable(); ok {
			for _, name := range hosts.keys {
				if addr, err := netip.ParseAddr(hosts.stringAt(name)); err == nil {
					names[strings.ToLower(name)] = addr
				}
			}
		}
	}
	var allow []string
	for _, e := range built {
		entryAllow := e.built.stringsAt("network", "allow")
		if _, err := network.ParseRules(entryAllow, names); err != nil {
			problems = append(problems, fmt.Sprintf("%s: services.%s.network: %v", e.origin(), e.name, err))
		}
		allow = append(allow, entryAllow...)
	}
	rules, rulesErr := network.ParseRules(allow, names)
	for _, e := range built {
		b := e.built
		for _, section := range []struct{ what, path string }{
			{"variable", "env"}, {"port", "network.ports"}, {"name", "network.hosts"}, {"tool", "tools"},
		} {
			if t, ok := b.lookup(strings.Split(section.path, ".")...).dataTable(); ok {
				for _, key := range t.keys {
					once(section.what, key, e.name)
				}
			}
		}
		if token := b.stringAt("http", "token"); token != "" {
			once("token", token, e.name)
		}
		for _, host := range b.stringsAt("http", "hosts") {
			name, _, _ := strings.Cut(host, ":")
			if rulesErr == nil && !network.AllowsName(rules, name) {
				warn(fmt.Sprintf("%s: services.%s.http: no network.allow rule lets the VM reach %s, so its token is "+
					"never used", e.origin(), e.name, host))
			}
		}
	}
	return problems
}
