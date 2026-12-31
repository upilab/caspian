// The configuration as a tree of values, each with the file it came from.
//
// The tree lets merging follow its rules and `caspian config show` print every value's origin.
// Tables keep their keys in the order they first appeared, and each list item keeps its own origin,
// since merging can build a list from several files.
//
// Key responsibilities:
//
//   - Values: each value holds its data, the file that set it, and the note that config show
//     prints after the origin.
//   - Tables: keys keep the order in which they first appeared, so free-form tables (services,
//     ports, env) print in the order the files gave them.
//   - Lookup: the value, string, strings or integer at a path of keys, or nil, "" or 0 when the
//     path does not hold one.

package config

// value is one value of the configuration and where it came from.
type value struct {
	// data is a string, an int64, a bool, a *list or a *table; nil for a key
	// with nothing after it, which changes nothing.
	data any
	// origin names the file that set the value, as config show prints it:
	// "defaults.yaml", "host.yaml", "orgs/org1/org.yaml", "caspian.yaml", a
	// module such as "module.gitlab.api", or "defaults" for a key's built-in
	// default.
	origin string
	// note follows the origin in config show, such as "($cache/downloads)".
	note string
	// line is the line of the file that holds the value, for messages; zero
	// for values that Caspian made.
	line int
	// quoted says that the file wrote the text in quotes, which config show
	// keeps.
	quoted bool
}

// list is a list value. Each item has its own origin, because merging can
// build a list from several files.
type list struct {
	items []*value
}

// table is a section whose keys keep the order in which they first
// appeared, so that free-form tables (services, ports, env) print in the
// order the files gave them.
type table struct {
	keys   []string
	values map[string]*value
}

// newTable returns an empty table.
func newTable() *table {
	return &table{values: map[string]*value{}}
}

// get returns the value of key, or nil.
func (t *table) get(key string) *value {
	return t.values[key]
}

// set gives key a value, keeping the key's place if it already exists.
func (t *table) set(key string, v *value) {
	if _, ok := t.values[key]; !ok {
		t.keys = append(t.keys, key)
	}
	t.values[key] = v
}

// subtable returns the table under key, creating it if needed. It returns nil
// if key holds something else.
func (t *table) subtable(key string) *table {
	v := t.get(key)
	if v == nil {
		sub := newTable()
		t.set(key, &value{data: sub})
		return sub
	}
	sub, _ := v.data.(*table)
	return sub
}

// lookup follows a path of keys through nested tables and returns the value,
// or nil.
func (t *table) lookup(path ...string) *value {
	current := t
	for i, key := range path {
		v := current.get(key)
		if v == nil || i == len(path)-1 {
			return v
		}
		next, ok := v.data.(*table)
		if !ok {
			return nil
		}
		current = next
	}
	return nil
}

// stringAt returns the string at a path, or "".
func (t *table) stringAt(path ...string) string {
	if v := t.lookup(path...); v != nil {
		s, _ := v.data.(string)
		return s
	}
	return ""
}

// stringsAt returns the strings of the list at a path.
func (t *table) stringsAt(path ...string) []string {
	v := t.lookup(path...)
	if v == nil {
		return nil
	}
	l, _ := v.data.(*list)
	if l == nil {
		return nil
	}
	out := make([]string, 0, len(l.items))
	for _, item := range l.items {
		if s, ok := item.data.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// intAt returns the integer at a path, or 0.
func (t *table) intAt(path ...string) int64 {
	if v := t.lookup(path...); v != nil {
		n, _ := v.data.(int64)
		return n
	}
	return 0
}

// copyValue copies a value, with its lists and tables, so that merging never
// changes a file's own tree.
func copyValue(v *value) *value {
	out := *v
	switch x := v.data.(type) {
	case *list:
		l := &list{}
		for _, item := range x.items {
			l.items = append(l.items, copyValue(item))
		}
		out.data = l
	case *table:
		t := newTable()
		for _, key := range x.keys {
			t.set(key, copyValue(x.values[key]))
		}
		out.data = t
	}
	return &out
}
