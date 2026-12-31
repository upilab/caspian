// Package config loads a project's configuration.
//
// An instance's configuration is the ordered merge of defaults.yaml, the org's org.yaml,
// caspian.yaml, the caspian.<name>.yaml files beside it, caspian.local.yaml, then the instance's
// section of each project file; a file that a layer
// includes comes right before it. This file reads the layers and merges everything but services;
// services.go builds the entries of services, build.go the result, complete.go its Go types and
// show.go what `caspian config show` prints.
//
// Key responsibilities:
//
//   - Layers: the files of an instance in their order, with the rules of where a key may be:
//     project.org in caspian.yaml alone, instance sections in the project's files only.
//   - Includes: each included file merged once, right before the file that includes it, with
//     cycles refused and secrets folders never read as configuration.
//   - Paths: ./, ~/, org: and org.<name>: paths made absolute, and the other orgs they name, which
//     project.other_orgs must list.
//   - Merge: sections key by key, lists that append with <list>_remove and <list>_clear, and keys
//     with nothing after them, which change nothing.
//   - Instances: the instances that the project's files declare.
//   - Built-in files: defaults.yaml and the modules, for `caspian config defaults`.
package config

import (
	"cmp"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"caspian/internal/state"
	"caspian/internal/ui"
)

// defaultsYAML is defaults.yaml, built into the binary so a release changes
// the defaults for everyone.
//
//go:embed defaults.yaml
var defaultsYAML []byte

// Defaults returns the built-in defaults.yaml, for `caspian config defaults`.
func Defaults() []byte { return slices.Clone(defaultsYAML) }

// builtInModules are the modules files that Caspian ships, built into the
// binary like defaults.yaml.
//
//go:embed modules/*.yaml
var builtInModules embed.FS

// BuiltInFile is a file built into Caspian, for `caspian config defaults`.
type BuiltInFile struct {
	// Name is the file's name, and Content what it holds.
	Name    string
	Content []byte
}

// BuiltInModules returns the built-in modules files, sorted by name.
func BuiltInModules() []BuiltInFile {
	entries, err := builtInModules.ReadDir("modules")
	if err != nil {
		panic(err) // the folder is built into the binary
	}
	files := make([]BuiltInFile, 0, len(entries))
	for _, e := range entries {
		content, err := builtInModules.ReadFile("modules/" + e.Name())
		if err != nil {
			panic(err)
		}
		files = append(files, BuiltInFile{Name: e.Name(), Content: content})
	}
	return files
}

// ModuleNames returns every module that an entry may use, as
// module.<name>, sorted.
func (m *Merged) ModuleNames() []string { return slices.Clone(m.result.modules) }

// ErrNoProject is returned when the folder has no caspian.yaml.
var ErrNoProject = errors.New("no caspian.yaml")

// personalOrg is the org that `caspian init` writes when --org names none,
// which Caspian creates on first use.
const personalOrg = "personal"

// MainInstance is the default instance, which every project has without
// declaring it.
const MainInstance = "main"

// Options say which project's configuration to load.
type Options struct {
	// Dir is the project's setup repository, which holds caspian.yaml.
	Dir string
	// Org is --org, which must be the org that caspian.yaml names.
	Org string
	// Instance names the instance whose configuration is wanted, which adds
	// its sections of the project's files; any instance but main must be
	// declared. Empty loads the project's configuration, with no instance.
	Instance string
	// Home is ~/.caspian.
	Home state.Home
}

// Merged is a project's merged configuration.
type Merged struct {
	// Config holds the merged values, for the rest of Caspian.
	Config Config
	// Instance is the instance it was loaded for, or "".
	Instance string
	// Warnings are problems that do not stop Caspian, to show to the user.
	Warnings []string
	// files are the layers, most general first.
	files []*file
	// tree holds the values that completion reads, with their origins.
	tree *table
	// home is ~/.caspian, to show paths with "~".
	home state.Home
	// setupDir is the project's setup repository, which no mount may share
	// as a whole, and moduleFolders the folders of its modules files, which
	// no mount may share at all (see protectedMount).
	setupDir      string
	moduleFolders []string
	// result is what config show prints: the layers, the general values and
	// the entries.
	result *buildResult
}

// Files returns the paths of the layers' files, most general first; the
// built-in defaults.yaml is listed by name, and a file is listed once even
// when it also gives an instance's section.
func (m *Merged) Files() []string {
	var out []string
	for _, f := range m.files {
		if !slices.Contains(out, f.path) {
			out = append(out, f.path)
		}
	}
	return out
}

// ProjectImage reads project.org and project.image from a setup repository's
// caspian.yaml alone, without the other files or any check: `caspian cleanup`
// learns which image a project names even when its whole configuration does
// not load.
func ProjectImage(dir string) (org, image string, err error) {
	path := filepath.Join(dir, "caspian.yaml")
	content, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	data, err := readYAML(content, "caspian.yaml")
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", path, err)
	}
	image = data.stringAt("project", "image")
	if image == "" {
		return "", "", fmt.Errorf("%s names no project.image", path)
	}
	return data.stringAt("project", "org"), image, nil
}

// loader reads the layers of one project's YAML configuration.
type loader struct {
	home state.Home
	// dir is the setup repository, and org the project's org.
	dir string
	org string
	// otherOrgs records each other org that a path names, with the file
	// that named it, for project.other_orgs to allow.
	otherOrgs map[string]string
	// seen records the included files already merged, and layers are the
	// files in merge order.
	seen   map[string]bool
	layers []*file
	// warnings are problems that do not stop Caspian, and sectionWarnings
	// those of each instance's sections, which only that instance gets.
	warnings        []string
	sectionWarnings map[string][]string
}

// Load reads, checks and merges a project's YAML configuration, and
// builds its entries. Every error names the file it comes from.
func Load(opts Options) (*Merged, error) {
	l := &loader{home: opts.Home, dir: opts.Dir, otherOrgs: map[string]string{}, seen: map[string]bool{}}
	defaults := &file{path: "defaults.yaml", title: "defaults.yaml (built in)", origin: "defaults.yaml",
		kind: kindDefaults}
	if err := l.parse(defaults, defaultsYAML, configFileKeys); err != nil {
		return nil, fmt.Errorf("built-in %w", err)
	}
	l.layers = append(l.layers, defaults)
	projectPath := filepath.Join(opts.Dir, "caspian.yaml")
	project, err := l.read(projectPath, kindProject)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ui.WithHelp(fmt.Errorf("%w in %s", ErrNoProject, opts.Home.Short(opts.Dir)),
			"`caspian init` creates one")
	}
	if err != nil {
		return nil, err
	}
	if l.org, err = chooseOrg(project, opts.Org); err != nil {
		return nil, err
	}
	if err := l.checkOrg(project); err != nil {
		return nil, err
	}
	files, err := l.projectFiles(project)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if err := l.resolvePaths(f.data, f.dir, f.title, ""); err != nil {
			return nil, err
		}
		if err := l.add(f, nil); err != nil {
			return nil, err
		}
	}
	if err := l.instanceSections(files, opts.Instance); err != nil {
		return nil, err
	}
	host, err := readHost(opts.Home)
	if err != nil {
		return nil, err
	}
	// host.yaml's user is the layer after the defaults: every org and project
	// on this machine has the developer's name and email until one sets its
	// own. Its limits and paths are no layer: no other file sets them.
	if user := host.get("user"); user != nil {
		data := newTable()
		data.set("user", user)
		l.layers = slices.Insert(l.layers, 1, &file{path: opts.Home.HostFile(), title: "host.yaml",
			origin: "host.yaml", kind: kindHost, dir: opts.Home.Dir, data: data})
	}
	return l.build(opts, host)
}

// chooseOrg returns the project's org, which caspian.yaml must name; --org,
// when given, must be the same.
func chooseOrg(project *file, selected string) (string, error) {
	named := project.data.stringAt("project", "org")
	switch {
	case named == "":
		return "", ui.WithHelp(fmt.Errorf("%s: project needs org, the org the project belongs to", project.title),
			"`org: personal` puts it in your personal org; `caspian org ls` lists the orgs")
	case selected != "" && named != selected:
		return "", fmt.Errorf("%s: the project belongs to org %q, not %q", project.title, named, selected)
	}
	return named, nil
}

// checkOrg refuses a project whose org is not on this machine, as in a setup repository cloned
// from another machine: the org's files, its secrets included, are not in the repository. The
// personal org is the exception, since Caspian creates it on first use.
func (l *loader) checkOrg(project *file) error {
	if l.org == personalOrg {
		return nil
	}
	if _, err := os.Stat(l.home.Org(l.org)); err == nil {
		return nil
	}
	return ui.WithHelp(fmt.Errorf("%s: the project's org, %s, is not on this machine", project.title, l.org),
		fmt.Sprintf("`caspian org add %s` creates it; its org.yaml and modules, if it has any, come from where "+
			"the org was made", l.org))
}

// projectFiles reads the org's org.yaml, when it has one, and the project's
// files in their order: caspian.yaml, the caspian.<name>.yaml files beside it
// in alphabetical order, and caspian.local.yaml last.
func (l *loader) projectFiles(project *file) ([]*file, error) {
	// Such a file in the caspian folder is not read: refused, so that no
	// change the developer made there is lost without a word.
	if misplaced, _ := filepath.Glob(filepath.Join(l.dir, CaspianFolder, "caspian.*.yaml")); len(misplaced) > 0 {
		return nil, ui.WithHelp(fmt.Errorf("%s: Caspian reads the project's caspian.*.yaml files beside "+
			"caspian.yaml, not in its %s folder", l.home.Short(misplaced[0]), CaspianFolder),
			"move it beside caspian.yaml: "+l.home.Short(filepath.Join(l.dir, filepath.Base(misplaced[0]))))
	}
	var files []*file
	org, err := l.read(filepath.Join(l.home.Org(l.org), "org.yaml"), kindOrg)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// An org without org.yaml adds nothing.
	case err != nil:
		return nil, err
	default:
		files = append(files, org)
	}
	files = append(files, project)
	siblings, err := projectSiblings(l.dir)
	if err != nil {
		return nil, err
	}
	local := filepath.Join(l.dir, "caspian.local.yaml")
	for _, path := range append(slices.DeleteFunc(siblings, func(p string) bool { return p == local }), local) {
		f, err := l.read(path, kindProject)
		if errors.Is(err, fs.ErrNotExist) && path == local {
			continue
		}
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	for _, f := range files {
		if err := l.checkPlaces(f); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// read reads one configuration file from disk. Its origin, which config show
// prints after each value, names it from the folder that holds it.
func (l *loader) read(path string, k kind) (*file, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	origin := l.origin(path)
	f := &file{path: path, title: origin, origin: origin, kind: k, dir: filepath.Dir(path)}
	if err := l.parse(f, content, configFileKeys); err != nil {
		return nil, err
	}
	return f, nil
}

// parse reads a file's YAML into f.data and checks it against the schema,
// then with keys, which refuses what belongs to another kind of file.
func (l *loader) parse(f *file, content []byte, keys func(*table) error) error {
	data, err := readYAML(content, f.origin)
	if err != nil {
		return fmt.Errorf("%s: %w", f.title, err)
	}
	if err := validate(data); err != nil {
		return fmt.Errorf("%s: %w", f.title, err)
	}
	if err := keys(data); err != nil {
		return fmt.Errorf("%s: %w", f.title, err)
	}
	f.data = data
	return nil
}

// origin names a file the way config show prints it: relative to
// ~/.caspian or to the setup repository, and with ~ for the home otherwise.
func (l *loader) origin(path string) string {
	for _, dir := range []string{l.home.Dir, l.dir} {
		if rel, err := filepath.Rel(dir, path); err == nil && filepath.IsLocal(rel) {
			return filepath.ToSlash(rel)
		}
	}
	return l.home.Short(path)
}

// checkPlaces refuses keys in a file that may not hold them: project.org is
// read from caspian.yaml alone, since it decides which org.yaml loads, and
// instances are declared only in the project's files.
func (l *loader) checkPlaces(f *file) error {
	if f.data.lookup("project", "org") != nil && f.path != filepath.Join(l.dir, "caspian.yaml") {
		return fmt.Errorf("%s: project.org is read from caspian.yaml alone, since it decides which org.yaml loads",
			f.title)
	}
	if f.kind != kindProject && f.data.get("instances") != nil {
		return fmt.Errorf("%s: instances are declared in the project's files: caspian.yaml and the files beside it",
			f.title)
	}
	return nil
}

// add appends a file to the layers, after the files it includes. chain is
// the path of includes that led here, to report a cycle.
func (l *loader) add(f *file, chain []string) error {
	chain = append(slices.Clone(chain), f.title)
	for _, path := range f.data.stringsAt("include") {
		if err := l.include(path, chain); err != nil {
			return err
		}
	}
	f.data = withoutKeys(f.data, "include")
	l.layers = append(l.layers, f)
	return nil
}

// include reads an included file and, first, the files it includes. A file
// is merged once, however many files include it.
func (l *loader) include(path string, chain []string) error {
	including := chain[len(chain)-1]
	title := l.origin(path)
	if slices.Contains(chain, title) {
		return fmt.Errorf("include cycle: %s", strings.Join(append(chain, title), " -> "))
	}
	if l.seen[path] {
		return nil
	}
	if l.inSecretsFolder(path) {
		return fmt.Errorf("%s: include %s: a secrets file is never read as configuration", including, title)
	}
	f, err := l.read(path, kindOrg)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s: include %s: the file does not exist", including, l.home.Short(path))
	}
	if err != nil {
		return err
	}
	if err := l.checkPlaces(f); err != nil {
		return err
	}
	if err := l.resolvePaths(f.data, f.dir, f.title, ""); err != nil {
		return err
	}
	l.seen[path] = true
	return l.add(f, chain)
}

// inSecretsFolder reports whether a path is in an org's secrets folder.
func (l *loader) inSecretsFolder(path string) bool {
	rel, err := filepath.Rel(filepath.Join(l.home.Dir, "orgs"), path)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	return len(parts) > 2 && parts[1] == "secrets"
}

// withoutKeys returns a table without some of its keys.
func withoutKeys(t *table, keys ...string) *table {
	out := newTable()
	for _, key := range t.keys {
		if !slices.Contains(keys, key) {
			out.set(key, t.values[key])
		}
	}
	return out
}

// instanceSections adds the instance's section of each project file as a
// layer, in the order of the files, and refuses an instance that no file
// declares. main always exists; no instance adds nothing.
func (l *loader) instanceSections(files []*file, instance string) error {
	declared := instance == "" || instance == MainInstance
	for _, f := range files {
		instances, ok := f.data.get("instances").dataTable()
		f.data = withoutKeys(f.data, "instances")
		if instance == "" || !ok {
			continue
		}
		section := instances.get(instance)
		if section == nil {
			continue
		}
		declared = true
		if t, ok := section.data.(*table); ok {
			title := f.title + " (instances." + instance + ")"
			data := copyValue(&value{data: t}).data.(*table)
			setOrigins(data, title)
			l.layers = append(l.layers, &file{path: f.path, title: title, origin: title, kind: kindInstance,
				dir: f.dir, data: data})
		}
	}
	l.warnings = append(l.warnings, l.sectionWarnings[instance]...)
	if !declared {
		return ui.WithHelp(fmt.Errorf("%s has no instance %s", l.home.Short(l.dir), instance),
			"declare it under instances: in caspian.yaml or a file beside it, such as "+instance+": {}")
	}
	return nil
}

// setOrigins gives every value of a table one origin.
func setOrigins(t *table, origin string) {
	for _, key := range t.keys {
		v := t.values[key]
		v.origin = origin
		switch x := v.data.(type) {
		case *table:
			setOrigins(x, origin)
		case *list:
			for _, item := range x.items {
				item.origin = origin
				if sub, ok := item.data.(*table); ok {
					setOrigins(sub, origin)
				}
			}
		}
	}
}

// CaspianFolder is the folder of a setup repository where `caspian init` puts
// the image's folder and the agents' instructions, and Caspian the project's
// schema for editors. No mount may share it.
const CaspianFolder = "caspian"

// projectSiblings returns the caspian.<name>.yaml files of a setup
// repository, beside its caspian.yaml, in alphabetical order.
func projectSiblings(dir string) ([]string, error) {
	siblings, err := filepath.Glob(filepath.Join(dir, "caspian.*.yaml"))
	if err != nil {
		return nil, err
	}
	slices.Sort(siblings)
	return siblings, nil
}

// InstanceNames returns the instances that a setup repository's files
// declare besides main, sorted.
func InstanceNames(dir string) ([]string, error) {
	siblings, err := projectSiblings(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, path := range append([]string{filepath.Join(dir, "caspian.yaml")}, siblings...) {
		content, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		data, err := readYAML(content, filepath.Base(path))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		if instances, ok := data.get("instances").dataTable(); ok {
			names = append(names, slices.DeleteFunc(slices.Clone(instances.keys), func(n string) bool {
				return n == MainInstance
			})...)
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// LoadAll loads a project's configuration for main and for every instance that its files
// declare: main first, then the others by name, each the way `caspian config check` checks it.
// opts.Instance is not used. The first that does not load is the error, which names the instance.
func LoadAll(opts Options) ([]*Merged, error) {
	names, err := InstanceNames(opts.Dir)
	if err != nil {
		return nil, err
	}
	var all []*Merged
	for _, name := range append([]string{MainInstance}, names...) {
		opts.Instance = name
		merged, err := Load(opts)
		if err != nil {
			if name != MainInstance {
				err = fmt.Errorf("instance %s: %w", name, err)
			}
			return nil, err
		}
		all = append(all, merged)
	}
	return all, nil
}

// dataTable returns a value's table, if it is one; it accepts nil.
func (v *value) dataTable() (*table, bool) {
	if v == nil {
		return nil, false
	}
	t, ok := v.data.(*table)
	return t, ok
}

// pathKeys are the values of a configuration file that are paths, relative
// to the file that writes them; mounts.folders has a path on its host side.
var pathKeys = [][]string{
	{"include"}, {"modules", "include"}, {"secrets", "include"}, {"agents", "instructions"},
	{"agents", "instructions_remove"}, {"project", "containerfile"},
}

// resolvePaths makes the paths of a file absolute, in its instances'
// sections too, whose warnings wait for their instance (see
// instanceSections). A mount's variable stays for later. instance names the
// section that t is, or is "".
func (l *loader) resolvePaths(t *table, dir, title, instance string) error {
	for _, keys := range pathKeys {
		v := t.lookup(keys...)
		if v == nil {
			continue
		}
		items := []*value{v}
		if x, ok := v.data.(*list); ok {
			items = x.items
		}
		for _, item := range items {
			text, ok := item.data.(string)
			if !ok {
				continue
			}
			path, err := l.resolve(text, dir, title)
			if err != nil {
				return err
			}
			item.data = path
		}
	}
	for _, key := range []string{"folders", "folders_remove"} {
		v := t.lookup("mounts", key)
		if v == nil {
			continue
		}
		for _, item := range v.data.(*list).items {
			host, guest, _ := strings.Cut(item.data.(string), ":")
			if !strings.HasPrefix(host, "$") {
				resolved, err := l.resolve(host, dir, title)
				if err != nil {
					return err
				}
				if filepath.IsAbs(host) {
					l.warnAbsolute(title, instance, item.data.(string))
				}
				host = resolved
			}
			item.data = host + ":" + guest
		}
	}
	if instances, ok := t.get("instances").dataTable(); ok {
		for _, name := range instances.keys {
			if section, ok := instances.values[name].dataTable(); ok {
				if err := l.resolvePaths(section, dir, title+" (instances."+name+")", name); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// warnAbsolute warns about a mount with an absolute host path, which may not
// exist on another machine; in an instance's section, for that instance only.
func (l *loader) warnAbsolute(title, instance, mount string) {
	warning := fmt.Sprintf("%s: mount %q uses an absolute host path, which may not exist on another machine",
		title, mount)
	if instance != "" {
		if l.sectionWarnings == nil {
			l.sectionWarnings = map[string][]string{}
		}
		l.sectionWarnings[instance] = append(l.sectionWarnings[instance], warning)
		return
	}
	l.warnings = append(l.warnings, warning)
}

// resolve makes one path absolute: ./ and plain paths are relative to the
// file's folder, ~/ is the home, org:<path> is in the project's org and
// org.<name>:<path> in another org, which project.other_orgs must list.
func (l *loader) resolve(path, dir, title string) (string, error) {
	if rest, ok := strings.CutPrefix(path, "org:"); ok {
		return l.inOrg(l.org, rest, path, title)
	}
	if rest, ok := strings.CutPrefix(path, "org."); ok {
		name, sub, found := strings.Cut(rest, ":")
		if found {
			if !orgName.MatchString(name) {
				return "", fmt.Errorf("%s: %s: %q is not an org's name", title, path, name)
			}
			if _, named := l.otherOrgs[name]; !named && name != l.org {
				l.otherOrgs[name] = title
			}
			return l.inOrg(name, sub, path, title)
		}
	}
	resolved := resolvePath(path, dir, l.home)
	l.noteOrgOf(resolved, title)
	return resolved, nil
}

// noteOrgOf records the org whose folder holds a plain path, when it is
// another org, so that project.other_orgs must list it as it must for an
// org.<name>: path. The path's links are followed, so that a link, which a
// cloned setup repository can hold, does not hide the org.
func (l *loader) noteOrgOf(path, title string) {
	orgs := l.home.Orgs()
	for _, p := range []string{path, realPath(path)} {
		for _, base := range []string{orgs, realPath(orgs)} {
			rel, err := filepath.Rel(base, p)
			if err != nil || rel == "." || !filepath.IsLocal(rel) {
				continue
			}
			name, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
			if _, named := l.otherOrgs[name]; !named && name != l.org {
				l.otherOrgs[name] = title
			}
		}
	}
}

// inOrg returns a path inside an org's folder, which it never leaves.
func (l *loader) inOrg(org, rest, written, title string) (string, error) {
	rest = strings.TrimPrefix(rest, "./")
	if !filepath.IsLocal(rest) {
		return "", fmt.Errorf("%s: %s: a path in an org never leaves the org's folder", title, written)
	}
	return filepath.Join(l.home.Org(org), rest), nil
}

// freeTables are the sections whose keys the developer chooses, so a key
// that ends in _remove or _clear is just a key there.
var freeTables = []string{"env", "with", "hosts", "ports", "tools"}

// mergeTables merges src, one layer's values, into dst. In each section, a
// layer's <list>_clear comes first, then its plain keys, then its
// <list>_remove, so one layer can empty a list, fill it and remove from it.
func mergeTables(dst, src *table, free bool, warn func(string)) {
	for _, pass := range []string{"_clear", "", "_remove"} {
		for _, key := range src.keys {
			v := src.values[key]
			base, op := listOperation(key, v, free)
			if op != pass {
				continue
			}
			switch op {
			case "_clear":
				if v.data == true {
					if current := dst.get(base); current != nil {
						if l, ok := current.data.(*list); ok {
							l.items = nil
						}
					}
				}
			case "_remove":
				removeItems(dst, key, base, v, warn)
			default:
				mergeValue(dst, key, v, warn)
			}
		}
	}
}

// listOperation splits a key such as allow_remove into the list it
// changes and the operation.
func listOperation(key string, v *value, free bool) (base, op string) {
	if free {
		return key, ""
	}
	if base, ok := strings.CutSuffix(key, "_remove"); ok {
		if _, isList := v.data.(*list); isList {
			return base, "_remove"
		}
	}
	if base, ok := strings.CutSuffix(key, "_clear"); ok {
		if _, isBool := v.data.(bool); isBool {
			return base, "_clear"
		}
	}
	return key, ""
}

// mergeValue sets one plain key: a section merges key by key, a list
// appends, and anything else replaces the earlier value. A key with nothing
// after it changes nothing, and true for a tool keeps the options it has.
func mergeValue(dst *table, key string, v *value, warn func(string)) {
	current := dst.get(key)
	switch x := v.data.(type) {
	case nil:
	case *table:
		sub, ok := current.dataTable()
		if !ok {
			sub = newTable()
			dst.set(key, &value{data: sub, origin: v.origin, line: v.line})
		}
		mergeTables(sub, x, slices.Contains(freeTables, key), warn)
	case *list:
		l, ok := current.listData()
		if !ok {
			l = &list{}
			dst.set(key, &value{data: l, origin: v.origin, line: v.line})
		}
		for _, item := range x.items {
			l.items = append(l.items, copyValue(item))
		}
	default:
		if _, isTable := current.dataTable(); isTable && x == true {
			return
		}
		dst.set(key, copyValue(v))
	}
}

// listData returns a value's list, if it is one; it accepts nil.
func (v *value) listData() (*list, bool) {
	if v == nil {
		return nil, false
	}
	l, ok := v.data.(*list)
	return l, ok
}

// removeItems removes from the list base every item equal to an item of
// a _remove list, and warns about an item that is not in the list.
func removeItems(dst *table, key, base string, v *value, warn func(string)) {
	current, _ := dst.get(base).listData()
	for _, entry := range v.data.(*list).items {
		before := 0
		if current != nil {
			before = len(current.items)
			current.items = slices.DeleteFunc(current.items, func(item *value) bool { return item.data == entry.data })
		}
		if current == nil || len(current.items) == before {
			warn(fmt.Sprintf("%s: %s: %q is not in the list", entry.origin, key, fmt.Sprint(entry.data)))
		}
	}
}

// otherOrgsAllowed refuses a path into another org that project.other_orgs
// does not list.
func (l *loader) otherOrgsAllowed(general *table) error {
	allowed := general.stringsAt("project", "other_orgs")
	names := make([]string, 0, len(l.otherOrgs))
	for name := range l.otherOrgs {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Compare(l.otherOrgs[a]+a, l.otherOrgs[b]+b) })
	for _, name := range names {
		if !slices.Contains(allowed, name) {
			return ui.WithHelp(fmt.Errorf("%s: a path names the org %s, which project.other_orgs does not list",
				l.otherOrgs[name], name), "add it with other_orgs: ["+name+"] under project, such as in "+
				"caspian.local.yaml")
		}
	}
	return nil
}
