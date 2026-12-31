// Running the tools' scripts, and the developer's edited copies of them.
//
// Key responsibilities:
//
//   - Runs: a script's install, update or status, from a private temporary folder with base.sh
//     beside it, and the edited copy instead of the built-in script when there is one.
//   - Edits: a copy in ~/.caspian-guest/tools/ that records the built-in script it came from, so
//     a run can say when the built-in one changed since; reset and diff.
//   - Rounds: the tools to install or update, after what they depend on, with one run of the
//     package manager and one cleaning of its caches.
//   - Lists: which tools are installed, and the configured ones that are missing.

package tools

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"caspian/internal/ui"
)

// builtInMark starts the line of an edited copy that records the built-in
// script it came from.
const builtInMark = "# built-in: sha256:"

// Runner runs the tools' scripts for one user.
type Runner struct {
	// Home is the user's home, where the scripts run and the edited copies
	// are.
	Home string
	// Version is caspian-guest's version, which an edited copy records.
	Version string
	// Out gets the scripts' output, and Err their errors and Caspian's lines
	// about them.
	Out, Err io.Writer
	// Env is the scripts' environment, to which a run adds the tool's
	// variables.
	Env []string
}

// EditedPath returns where the edited copy of a tool's script is.
func (r Runner) EditedPath(name string) string {
	return filepath.Join(r.Home, ".caspian-guest", "tools", name+".sh")
}

// Run runs a tool's script with a command: install, update or status. The
// edited copy runs instead of the built-in script when there is one, and
// for install and update a line says so, and whether the built-in script
// changed since the copy was made.
func (r Runner) Run(tool Tool, command string) error {
	builtin, err := builtIn(tool.Name)
	if err != nil {
		return err
	}
	script := builtin
	edited, err := os.ReadFile(r.EditedPath(tool.Name))
	switch {
	case err == nil:
		script = edited
		if command == "install" || command == "update" {
			ui.New(r.Out).Note(fmt.Sprintf("%s runs your copy, %s", tool.Name, r.EditedPath(tool.Name)))
			// A copy written by hand records no built-in script.
			if mark := recorded(edited); mark != "" && mark != digest(builtin) {
				ui.New(r.Err).Warn(fmt.Sprintf("%s's built-in script changed since you copied it", tool.Name),
					fmt.Sprintf("`caspian-guest tools diff %s` shows how", tool.Name))
			}
		}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	dir, err := os.MkdirTemp("", "caspian-guest-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	base, err := scripts.ReadFile("scripts/" + baseScript)
	if err != nil {
		return err
	}
	basePath, scriptPath := filepath.Join(dir, baseScript), filepath.Join(dir, tool.Name+".sh")
	for path, data := range map[string][]byte{basePath: base, scriptPath: script} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return err
		}
	}
	cmd := exec.Command("sh", scriptPath, command)
	cmd.Dir = r.Home
	cmd.Env = append(slices.Clone(r.Env), "CASPIAN_TOOL="+tool.Name, "CASPIAN_TOOL_VERSION="+tool.Version,
		"CASPIAN_BASE="+basePath)
	cmd.Stdout, cmd.Stderr = r.Out, r.Err
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", tool.Name, command, err)
	}
	return nil
}

// Installed reports whether a tool is installed and can run, as its script's
// status says: by default, its command and what it depends on are there.
func (r Runner) Installed(tool Tool) bool {
	quiet := r
	quiet.Out, quiet.Err = io.Discard, io.Discard
	return quiet.Run(tool, "status") == nil
}

// Depends returns the commands that a tool and its install use, as its
// script's depends and install_depends say.
func (r Runner) Depends(tool Tool) ([]string, error) {
	var out strings.Builder
	quiet := r
	quiet.Out, quiet.Err = &out, r.Err
	if err := quiet.Run(tool, "depends"); err != nil {
		return nil, err
	}
	return strings.Fields(out.String()), nil
}

// base runs one of base.sh's functions with arguments, for what
// caspian-guest does once for every tool of a round, and returns its
// standard output when out is nil.
func (r Runner) base(out io.Writer, function string, args ...string) (string, error) {
	dir, err := os.MkdirTemp("", "caspian-guest-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	base, err := scripts.ReadFile("scripts/" + baseScript)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, baseScript)
	if err := os.WriteFile(path, base, 0o600); err != nil {
		return "", err
	}
	cmd := exec.Command("sh", append([]string{"-c", `. "$CASPIAN_BASE" && "$@"`, "sh", function}, args...)...)
	cmd.Dir = r.Home
	cmd.Env = append(slices.Clone(r.Env), "CASPIAN_TOOL=caspian-guest", "CASPIAN_BASE="+path)
	var captured strings.Builder
	cmd.Stdout, cmd.Stderr = out, r.Err
	if out == nil {
		cmd.Stdout = &captured
	}
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %w", function, err)
	}
	return strings.TrimSpace(captured.String()), nil
}

// Each installs or updates each tool named, with the options that the
// configuration gives it; with no names, each configured tool, and with
// neither, it says so. install leaves a tool that is installed as it is,
// so it can run again in a build or a VM; update runs each again. What the
// tools depend on comes first, with one run of the package manager, whose
// caches are cleaned after the last tool. It stops at the first tool that
// fails.
func (r Runner) Each(command string, names []string, configured []Tool) error {
	p := ui.New(r.Out)
	tools := configured
	if len(names) > 0 {
		tools = nil
		for _, name := range names {
			tool := Tool{Name: name}
			if i := slices.IndexFunc(configured, func(t Tool) bool { return t.Name == name }); i >= 0 {
				tool = configured[i]
			}
			tools = append(tools, tool)
		}
	}
	if len(tools) == 0 {
		// Not an error: a build whose project has no tools yet still works.
		p.Note(fmt.Sprintf("the configuration names no tool, so there is none to %s; run `caspian-guest tools list` "+
			"to see them.", command))
		return nil
	}
	var plan []Tool
	var depends []string
	for _, tool := range tools {
		if command == "install" && r.Installed(tool) {
			p.Step("Installed", tool.Name, fmt.Sprintf("already; `caspian-guest tools update %s` updates it", tool.Name))
			continue
		}
		d, err := r.Depends(tool)
		if err != nil {
			return err
		}
		plan = append(plan, tool)
		depends = append(depends, d...)
	}
	if len(plan) == 0 {
		return nil
	}
	packages, err := r.base(nil, "missing", depends...)
	if err != nil {
		return err
	}
	if packages != "" {
		// After the last tool, or after a failed install, which may have
		// fetched the lists.
		defer func() {
			if _, err := r.base(r.Out, "clean"); err != nil {
				ui.New(r.Err).Warn(err.Error())
			}
		}()
		start := time.Now()
		p.Doing("Installing", packages, "what the tools depend on")
		if _, err := r.base(r.Out, "packages", strings.Fields(packages)...); err != nil {
			return err
		}
		p.Step("Installed", packages, "in "+since(start))
	}
	verbs := map[string][2]string{"install": {"Installing", "Installed"}, "update": {"Updating", "Updated"}}[command]
	for _, tool := range plan {
		// What it depends on was all it missed, as for developer-basic, or for
		// a tool in the home after `caspian recreate`.
		if command == "install" && packages != "" && r.Installed(tool) {
			p.Step("Installed", tool.Name, "with what it depends on")
			continue
		}
		start := time.Now()
		p.Doing(verbs[0], tool.Name, tool.Version)
		if err := r.Run(tool, command); err != nil {
			return err
		}
		p.Step(verbs[1], tool.Name, "in "+since(start))
	}
	return nil
}

// since returns the time since start, for a step's detail: "12 s".
func since(start time.Time) string {
	return fmt.Sprintf("%.0f s", time.Since(start).Seconds())
}

// Missing returns the names of the configured tools that are not installed,
// or that miss what they depend on.
func (r Runner) Missing(configured []Tool) []string {
	var missing []string
	for _, tool := range configured {
		if !r.Installed(tool) {
			missing = append(missing, tool.Name)
		}
	}
	return missing
}

// List writes a table of the tools Caspian supports, each with its short
// description from its built-in script.
func List(out io.Writer) {
	table := ui.Table{Header: []string{"TOOL", "DESCRIPTION"}}
	for _, name := range Names() {
		table.Add(ui.Cell{Text: name, Style: ui.Bold}, ui.Cell{Text: Description(name)})
	}
	ui.New(out).Write(table)
}

// Status writes a table with a row per tool that Caspian supports: whether
// it is installed and which script it runs.
func (r Runner) Status() error {
	table := ui.Table{Header: []string{"TOOL", "STATE", "SCRIPT"}}
	for _, name := range Names() {
		state := ui.Cell{Text: "○ not installed", Style: ui.Dim}
		if r.Installed(Tool{Name: name}) {
			state = ui.Cell{Text: "● installed", Style: ui.Green}
		}
		script := ui.Cell{Text: "built-in", Style: ui.Dim}
		if _, err := os.Stat(r.EditedPath(name)); err == nil {
			script = ui.Cell{Text: "your copy, " + r.EditedPath(name)}
		}
		table.Add(ui.Cell{Text: name, Style: ui.Bold}, state, script)
	}
	ui.New(r.Out).Write(table)
	return nil
}

// Edit writes a copy of a tool's built-in script to EditedPath, with a
// header that says what it is, and writes base.sh beside it so the script
// can also be run directly (`sh ~/.caspian-guest/tools/<tool>.sh <command>`).
// A copy that exists stays as it is.
func (r Runner) Edit(name string) error {
	builtin, err := builtIn(name)
	if err != nil {
		return err
	}
	base, err := scripts.ReadFile("scripts/" + baseScript)
	if err != nil {
		return err
	}
	path := r.EditedPath(name)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, baseScript), base, 0o644); err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		ui.New(r.Out).Note(fmt.Sprintf("Your copy of %s's script is already %s; edit it there.", name, path))
		return nil
	}
	header := fmt.Sprintf("# Your copy of caspian-guest %s's script for %s: `caspian-guest tools install %s`\n"+
		"# runs it instead of the built-in one, and `caspian-guest tools reset %s` goes back.\n%s%s\n",
		r.Version, name, name, name, builtInMark, digest(builtin))
	if err := os.WriteFile(path, append([]byte(header), builtin...), 0o644); err != nil {
		return err
	}
	p := ui.New(r.Out)
	p.Step("Written", path, "your copy of "+name+"'s script (with "+baseScript+" beside it)")
	p.Note(fmt.Sprintf("Edit it there: `caspian-guest tools install %s` runs it instead of the built-in one, "+
		"or run `sh %s install` directly. It survives restarts and `caspian recreate`.", name, path))
	return nil
}

// Reset deletes the edited copy of a tool's script, so the built-in one runs
// again. When no edited scripts remain, it removes the copy of base.sh too.
func (r Runner) Reset(name string) error {
	if _, err := builtIn(name); err != nil {
		return err
	}
	path := r.EditedPath(name)
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		ui.New(r.Out).Note(fmt.Sprintf("%s has no copy; its built-in script runs.", name))
		return nil
	}
	if err == nil {
		dir := filepath.Dir(path)
		if entries, readErr := os.ReadDir(dir); readErr == nil &&
			len(entries) == 1 && entries[0].Name() == baseScript {
			_ = os.Remove(filepath.Join(dir, baseScript))
		}
		ui.New(r.Out).Step("Removed", path, "the built-in script of "+name+" runs again")
	}
	return err
}

// Diff writes how the edited copy differs from the built-in script, with
// diff -u.
func (r Runner) Diff(name string) error {
	builtin, err := builtIn(name)
	if err != nil {
		return err
	}
	path := r.EditedPath(name)
	if _, err := os.Stat(path); err != nil {
		return ui.WithHelp(fmt.Errorf("%s has no copy to compare", name),
			fmt.Sprintf("`caspian-guest tools edit %s` makes one", name))
	}
	dir, err := os.MkdirTemp("", "caspian-guest-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	edited, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// The copy's header is not part of the script.
	if _, body, ok := strings.Cut(string(edited), builtInMark); ok {
		_, body, _ = strings.Cut(body, "\n")
		edited = []byte(body)
	}
	original, copied := filepath.Join(dir, "built-in.sh"), filepath.Join(dir, "copy.sh")
	for file, data := range map[string][]byte{original: builtin, copied: edited} {
		if err := os.WriteFile(file, data, 0o600); err != nil {
			return err
		}
	}
	cmd := exec.Command("diff", "-u", "--label", "built-in "+name+".sh", "--label", path, original, copied)
	cmd.Stdout, cmd.Stderr = r.Out, r.Err
	err = cmd.Run()
	// diff exits with 1 when the files differ.
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil
	}
	return err
}

// digest returns the SHA-256 of a script, in hexadecimal.
func digest(script []byte) string {
	sum := sha256.Sum256(script)
	return hex.EncodeToString(sum[:])
}

// recorded returns the digest that an edited copy records of the built-in
// script it came from, or "".
func recorded(edited []byte) string {
	for _, line := range strings.Split(string(edited), "\n") {
		if digest, ok := strings.CutPrefix(line, builtInMark); ok {
			return strings.TrimSpace(digest)
		}
	}
	return ""
}
