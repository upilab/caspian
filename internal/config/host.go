// host.yaml: this machine's paths and limits, and its developer's name and email.
//
// host.yaml describes the machine rather than a project: where Caspian keeps its state, caches and
// runtime files, how much of the machine its VMs may use, and who works on it. Commands that work
// outside a project read it here, and `caspian setup` writes its memory limit and its user.
//
// Key responsibilities:
//
//   - Reading: [HostPaths], the paths with their defaults, [HostMemoryLimit] and [HostUser].
//   - Writing: [SetMemoryLimit] and [SetUser] add limits.memory and user to host.yaml, keeping the
//     rest of the file, and never leave it broken.

package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"caspian/internal/state"
)

// readHost reads ~/.caspian/host.yaml, which describes this machine, with
// its paths made absolute. It is optional: without it, the paths' defaults
// apply and limits are unset.
func readHost(home state.Home) (*table, error) {
	path := home.HostFile()
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return newTable(), nil
	}
	if err != nil {
		return nil, err
	}
	f := &file{path: path, title: "host.yaml", origin: "host.yaml", dir: home.Dir}
	l := &loader{home: home}
	if err := l.parse(f, content, hostFileKeys); err != nil {
		return nil, err
	}
	if paths, ok := f.data.get("paths").dataTable(); ok {
		for _, key := range paths.keys {
			if v := paths.values[key]; v.data != nil {
				v.data = resolvePath(v.data.(string), home.Dir, home)
			}
		}
	}
	return f.data, nil
}

// HostPaths returns this machine's paths: host.yaml's, with the defaults for
// what it does not set. Commands that work outside a project use them.
func HostPaths(home state.Home) (state.Paths, error) {
	paths := state.DefaultPaths(home)
	host, err := readHost(home)
	if err != nil {
		return state.Paths{}, err
	}
	for key, target := range map[string]*string{"state": &paths.State, "cache": &paths.Cache, "run": &paths.Run} {
		if value := host.stringAt("paths", key); value != "" {
			*target = value
		}
	}
	return paths, nil
}

// HostMemoryLimit returns limits.memory of host.yaml, or 0 when it sets
// none, for `caspian doctor`.
func HostMemoryLimit(home state.Home) (int64, error) {
	host, err := readHost(home)
	if err != nil {
		return 0, err
	}
	text := host.stringAt("limits", "memory")
	if text == "" {
		return 0, nil
	}
	return ParseSize(text)
}

// HostUser returns user of host.yaml, the developer's name and email, each
// empty when it sets none, for `caspian setup`.
func HostUser(home state.Home) (User, error) {
	host, err := readHost(home)
	if err != nil {
		return User{}, err
	}
	return User{Name: host.stringAt("user", "name"), Email: host.stringAt("user", "email")}, nil
}

// SetMemoryLimit writes limits.memory into host.yaml, for `caspian setup`:
// into its limits section when it has one, else in a new one at the end. A
// new file is the template's, with its schema, the line that says which
// version wrote it, and examples.
func SetMemoryLimit(home state.Home, memory string) error {
	if _, err := ParseSize(memory); err != nil {
		return err
	}
	text, fresh, err := hostText(home, memory)
	if err != nil {
		return err
	}
	if !fresh {
		text = withLine(text, "limits", "", "memory: "+memory)
	}
	return writeHost(home, text, "`memory: "+memory+"` under limits", func(check *table) bool {
		return check.stringAt("limits", "memory") == memory
	})
}

// userComment stands above the user section that [SetUser] adds.
const userComment = "# Your name and email, which Git in the VMs commits with. An org's org.yaml, a project's\n" +
	"# file or an instance may set its own."

// SetUser writes what user holds of user.name and user.email into host.yaml,
// for `caspian setup`: into its user section when it has one, else in a new
// one at the end. A text that cannot be an author is refused.
func SetUser(home state.Home, user User) error {
	// The email goes in first: each line is added at the top of the section,
	// so the name ends above it.
	var lines []string
	for _, part := range []struct{ key, text string }{{"email", user.Email}, {"name", user.Name}} {
		if part.text == "" {
			continue
		}
		if problem := authorProblem(part.text); problem != "" {
			return fmt.Errorf("the %s %s", part.key, problem)
		}
		lines = append(lines, part.key+": "+strconv.Quote(part.text))
	}
	text, _, err := hostText(home, "")
	if err != nil {
		return err
	}
	for _, line := range lines {
		text = withLine(text, "user", userComment, line)
	}
	return writeHost(home, text, "name and email under user", func(check *table) bool {
		return (user.Name == "" || check.stringAt("user", "name") == user.Name) &&
			(user.Email == "" || check.stringAt("user", "email") == user.Email)
	})
}

// hostText returns host.yaml's text. On a machine without the file it is the
// template's, which fresh tells, with memory as its limits.memory when setup
// was given one.
func hostText(home state.Home, memory string) (text string, fresh bool, err error) {
	data, err := os.ReadFile(home.HostFile())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		text, err = render("host.yaml", templateData{Generated: GeneratedLine(), Memory: memory})
		return text, true, err
	case err != nil:
		return "", false, err
	}
	return string(data), false, nil
}

// writeHost replaces host.yaml with text, once text reads as a host.yaml
// and has what was added, which has tells: host.yaml is never left broken
// (a section written on one line, for example, cannot take a line below it).
// what names the addition, for the message that tells the developer to add it.
func writeHost(home state.Home, text, what string, has func(*table) bool) error {
	path := home.HostFile()
	check, err := readYAML([]byte(text), "host.yaml")
	if err == nil {
		err = validate(check)
	}
	if err == nil {
		err = hostFileKeys(check)
	}
	if err != nil || !has(check) {
		return fmt.Errorf("%s: add %s yourself (%v)", home.Short(path), what, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return state.WriteFile(path, []byte(text), 0o644)
}

// withLine adds a line to a section of a host.yaml's text, at the top of the
// section and at the indent of its next line, or in a new section at the
// end, below comment when there is one.
func withLine(text, section, comment, line string) string {
	// The line that opens the section, with a comment after it or none.
	header := regexp.MustCompile(`^` + regexp.QuoteMeta(section) + `:\s*(#.*)?$`)
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if !header.MatchString(l) {
			continue
		}
		indent := "  "
		for _, next := range lines[i+1:] {
			trimmed := strings.TrimLeft(next, " ")
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			if n := len(next) - len(trimmed); n > 0 {
				indent = next[:n]
			}
			break
		}
		return strings.Join(append(lines[:i+1], append([]string{indent + line}, lines[i+1:]...)...), "\n")
	}
	text = strings.TrimRight(text, "\n")
	if text != "" {
		text += "\n\n"
	}
	if comment != "" {
		text += comment + "\n"
	}
	return text + section + ":\n  " + line + "\n"
}
