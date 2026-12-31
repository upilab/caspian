// Building an instance's configuration from its YAML layers.
//
// Caspian merges everything but services layer by layer, collects services by name, builds each
// entry on its own and checks the result. The result fills [Config], the typed values the rest of
// Caspian uses, through the same completion and checks as before.
//
// Key responsibilities:
//
//   - Build: the general values, the entries in the order their names first appear, the modules
//     that no entry uses, and every problem at once.
//   - Config: the entries' rules, names, ports, services, variables and tools gathered into the
//     table that completion reads, sharing the values, so that what completion expands, such as a
//     mount's variable, shows in config show.

package config

import (
	"errors"
	"strings"
)

// buildResult is what config show prints of a YAML configuration: the layers,
// the general values, the entries and the modules that no entry uses.
type buildResult struct {
	layers  []*file
	general *table
	entries []*entry
	unused  []*module
	// modules names every module that an entry may use, as module.<name>, and
	// registry holds them by name.
	modules  []string
	registry map[string]*module
}

// build merges the layers, builds the entries, checks the result and
// completes it into a Merged configuration.
func (l *loader) build(opts Options, host *table) (*Merged, error) {
	m := &Merged{Instance: opts.Instance, files: l.layers, home: l.home, setupDir: opts.Dir}
	warn := func(w string) { m.Warnings = append(m.Warnings, w) }
	m.Warnings = append(m.Warnings, l.warnings...)

	general := newTable()
	entries := map[string]*entry{}
	var order []string
	for _, f := range l.layers {
		collectEntries(f.data.get("services"), f.origin, entries, &order, warn)
		mergeTables(general, withoutKeys(f.data, "services"), false, warn)
	}
	if err := l.otherOrgsAllowed(general); err != nil {
		return nil, err
	}
	m.moduleFolders = general.stringsAt("modules", "include")
	registry, err := l.loadModules(m.moduleFolders)
	if err != nil {
		return nil, err
	}

	result := &buildResult{layers: l.layers, general: general, modules: moduleNames(registry), registry: registry}
	var problems []string
	var built []*entry
	used := map[string]bool{}
	for _, name := range order {
		e := entries[name]
		result.entries = append(result.entries, e)
		if e.off != "" {
			continue
		}
		if e.from != nil {
			used[strings.TrimPrefix(e.from.data.(string), "module.")] = true
		}
		if found := buildEntry(e, registry, warn); len(found) > 0 {
			problems = append(problems, found...)
			continue
		}
		built = append(built, e)
	}
	problems = append(problems, checkTogether(built, warn)...)
	if len(problems) > 0 {
		return nil, errors.New(strings.Join(problems, "\n"))
	}
	for _, name := range moduleNames(registry) {
		if module := registry[strings.TrimPrefix(name, "module.")]; !used[module.name] {
			result.unused = append(result.unused, module)
		}
	}
	m.result = result
	m.tree = completionTree(general, built, host)
	if err := m.complete(l.org, l.home); err != nil {
		return nil, err
	}
	return m, nil
}

// completionTree gathers a YAML configuration into the table that
// completion reads: the entries' rules, names, ports, services, variables and
// tools beside the general values and this machine's limits and paths. The
// values are shared, not copied, so that what completion changes shows in
// config show.
func completionTree(general *table, built []*entry, host *table) *table {
	t := newTable()
	for _, key := range []string{"project", "user", "resources", "agents"} {
		if v := general.get(key); v != nil {
			t.set(key, v)
		}
	}
	if v := general.lookup("system", "timezone"); v != nil {
		t.set("timezone", v)
	}
	for _, key := range []string{"limits", "paths"} {
		if v := host.get(key); v != nil {
			t.set(key, v)
		}
	}
	if v := general.lookup("mounts", "folders"); v != nil {
		t.set("mounts", v)
	}
	if v := general.lookup("secrets", "include"); v != nil {
		t.subtable("secrets").set("folders", v)
	}
	if build, ok := general.get("build").dataTable(); ok {
		out := t.subtable("build")
		for _, key := range []string{"cpu", "memory", "memory_min"} {
			if v := build.lookup("resources", key); v != nil {
				out.set(key, v)
			}
		}
		// The build's entries, as services' are: each one's rules, and false for one turned off.
		allow := &list{}
		if entries, ok := build.get("services").dataTable(); ok {
			for _, name := range entries.keys {
				if rules, ok := entries.lookup(name, "network", "allow").listData(); ok {
					allow.items = append(allow.items, rules.items...)
				}
			}
		}
		out.set("allow", &value{data: allow})
	}
	allow := &list{}
	for _, e := range built {
		b := e.built
		if rules, ok := b.lookup("network", "allow").listData(); ok {
			allow.items = append(allow.items, rules.items...)
		}
		for _, section := range []struct{ from, to string }{
			{"network.ports", "ports"}, {"network.hosts", "hosts"}, {"env", "env"},
		} {
			if values, ok := b.lookup(strings.Split(section.from, ".")...).dataTable(); ok {
				out := t.subtable(section.to)
				for _, key := range values.keys {
					out.set(key, values.values[key])
				}
			}
		}
		if v := b.get("http"); v != nil {
			t.subtable("services").subtable("http").set(e.name, v)
		}
		if v := b.get("git"); v != nil {
			t.subtable("services").subtable("git").set(e.name, v)
		}
		if tools, ok := b.get("tools").dataTable(); ok {
			for _, name := range tools.keys {
				v := tools.values[name]
				names, _ := t.get("tools").listData()
				if names == nil {
					names = &list{}
					t.set("tools", &value{data: names, origin: v.origin})
				}
				names.items = append(names.items, &value{data: name, origin: v.origin})
				if options, ok := v.dataTable(); ok {
					t.subtable("tool").set(name, &value{data: options, origin: v.origin})
				}
			}
		}
	}
	t.subtable("network").set("allow", &value{data: allow})
	return t
}
