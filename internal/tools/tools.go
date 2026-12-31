// Package tools installs the AI tools, in image builds and in the VM, for caspian-guest.
//
// Each tool is one short POSIX sh script, embedded in the program, on a shared base.sh that holds
// what they have in common. A developer can extract a tool's script to change it; the edited
// copy then runs instead.
//
// Key responsibilities:
//
//   - Scripts: the tools Caspian supports ([Names]) and their built-in scripts.
//   - Configuration: the tools that the entries name, each with `true` or its options: from the
//     configuration file in the VM, the entries' `tools`, or from the CASPIAN_TOOLS build
//     argument in a build, which holds the tools as YAML ([Here], [Document]).
//   - Runs: a tool's install, update and status, with the edited copy when there is one
//     ([Runner]).
//   - Edits: extracting a script, going back to the built-in one, and what changed since.
package tools

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"caspian/internal/protocol"
)

// scripts holds base.sh and one script per tool, named <tool>.sh.
//
//go:embed scripts/*.sh
var scripts embed.FS

// baseScript is the script that every tool's script loads.
const baseScript = "base.sh"

// ConfigFile is the instance's configuration in the VM.
const ConfigFile = "/etc/caspian/config.yaml"

// Names returns the tools Caspian supports, in name order.
func Names() []string {
	entries, _ := fs.ReadDir(scripts, "scripts")
	var names []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".sh"); ok && e.Name() != baseScript {
			names = append(names, name)
		}
	}
	return names
}

// Supported reports whether Caspian supports a tool.
func Supported(name string) bool { return slices.Contains(Names(), name) }

// Description returns the short description set in a built-in tool's script,
// or "" when it has none.
func Description(name string) string {
	data, err := builtIn(name)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "description=")
		if !ok {
			continue
		}
		if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') ||
			(value[0] == '\'' && value[len(value)-1] == '\'')) {
			return value[1 : len(value)-1]
		}
		return value
	}
	return ""
}

// builtIn returns the built-in script of a supported tool.
func builtIn(name string) ([]byte, error) {
	if !Supported(name) {
		return nil, fmt.Errorf("unknown tool %s; caspian-guest supports %s", name, strings.Join(Names(), ", "))
	}
	return scripts.ReadFile("scripts/" + name + ".sh")
}

// Tool is a tool that the configuration names, with its options.
type Tool struct {
	// Name is the tool's name, such as claude-code.
	Name string
	// Version is the version to install, or "" for the latest.
	Version string
}

// options are a tool's value in YAML: `true`, or its options.
type options struct {
	Version string `yaml:"version"`
}

// UnmarshalYAML reads `true`, a tool without options, or the options.
func (o *options) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		var on bool
		if err := n.Decode(&on); err != nil || !on {
			return fmt.Errorf("line %d: a tool is true or its options, such as {version: \"1.2.3\"}", n.Line)
		}
		return nil
	}
	type plain options
	return n.Decode((*plain)(o))
}

// configDocument is the configuration file in the VM, as far as tools go:
// each entry's tools.
type configDocument struct {
	Services map[string]struct {
		Tools map[string]options `yaml:"tools"`
	} `yaml:"services"`
}

// Parse returns the tools that the entries of a configuration file name, in
// name order, each with its options.
func Parse(data []byte) ([]Tool, error) {
	var doc configDocument
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	all := map[string]options{}
	for _, entry := range doc.Services {
		for name, o := range entry.Tools {
			all[name] = o
		}
	}
	return sorted(all), nil
}

// ParseArg returns the tools of the build argument, in name order.
func ParseArg(data []byte) ([]Tool, error) {
	var all map[string]options
	if err := yaml.Unmarshal(data, &all); err != nil {
		return nil, err
	}
	return sorted(all), nil
}

// sorted returns tools by name, with their options.
func sorted(all map[string]options) []Tool {
	tools := make([]Tool, 0, len(all))
	for name, o := range all {
		tools = append(tools, Tool{Name: name, Version: o.Version})
	}
	slices.SortFunc(tools, func(a, b Tool) int { return strings.Compare(a.Name, b.Name) })
	return tools
}

// Document returns the tools as the value of the build argument: YAML, one
// tool per line in name order, with `true` or its options, such as
//
//	claude-code: {version: "2.1.332"}
//	developer-basic: true
//
// With no tools, it is the empty mapping (`{}`).
func Document(tools []Tool) string {
	if len(tools) == 0 {
		return "{}\n"
	}
	byName := slices.Clone(tools)
	slices.SortFunc(byName, func(a, b Tool) int { return strings.Compare(a.Name, b.Name) })
	var b strings.Builder
	for _, t := range byName {
		value := "true"
		if t.Version != "" {
			value = fmt.Sprintf("{version: %q}", t.Version)
		}
		fmt.Fprintf(&b, "%s: %s\n", t.Name, value)
	}
	return b.String()
}

// Configured returns the tools that the configuration file at path names, in
// name order; none when there is no file, as in a build that does not get
// one.
func Configured(path string) ([]Tool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	tools, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return tools, nil
}

// Here returns the configured tools where caspian-guest runs: in an image
// build, from the build argument, which the Containerfile declares when it
// installs the configured tools; in the VM, from the configuration file.
func Here() ([]Tool, error) {
	if arg, ok := os.LookupEnv(protocol.ToolsArg); ok {
		tools, err := ParseArg([]byte(arg))
		if err != nil {
			return nil, fmt.Errorf("the build argument %s: %w", protocol.ToolsArg, err)
		}
		return tools, nil
	}
	return Configured(ConfigFile)
}
