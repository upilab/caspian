// `caspian setup` and `caspian setup --remove`.
//
// Setup needs no root; the checks whose failures need it name the commands to run.
//
// Key responsibilities:
//
//   - Install: checks the machine first, installs the components, from the release folder it runs
//     from or downloaded, and copies the binary to ~/.local/bin, offering to put it on PATH. Over
//     another version it is an update, which cleans up as `caspian self-update` does.
//   - Configure: asks for limits.memory and for the developer's name and email, offers the SSH
//     Include line and installs completion.
//   - Check: runs the checks of `caspian doctor` and lists every place Caspian keeps its files.
//   - Remove: --remove deletes those places after the typed word caspian, and refuses while a VM
//     runs.

package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"caspian"
	"caspian/internal/cli"
	"caspian/internal/config"
	"caspian/internal/doctor"
	"caspian/internal/scheduler"
	"caspian/internal/selfupdate"
	"caspian/internal/ssh"
	"caspian/internal/state"
	"caspian/internal/ui"
)

// newSetupCommands builds `caspian setup`.
func newSetupCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	var memory string
	var user config.User
	var remove, force bool
	setupCmd := &cobra.Command{
		Use:   "setup",
		Short: "Prepare this machine for Caspian without root; --remove deletes everything Caspian keeps",
		Args:  cli.MaxArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if remove {
				return removeCaspian(cmd, g, force)
			}
			return setupCaspian(cmd, g, memory, user)
		},
	}
	setupCmd.Flags().StringVar(&memory, "memory", "",
		"limits.memory: the memory all VMs may use together, a `size` such as 8GB")
	setupCmd.Flags().StringVar(&user.Name, "name", "",
		"user.name: your `name`, which Git in the VMs commits with")
	setupCmd.Flags().StringVar(&user.Email, "email", "",
		"user.email: your `email`, which Git in the VMs commits with")
	setupCmd.Flags().BoolVar(&remove, "remove", false, "delete every place Caspian keeps its files")
	setupCmd.Flags().BoolVar(&force, "force", false, "with --remove, do not ask to type caspian")
	commands = append(commands, setupCmd)

	return commands
}

// prerequisites checks the machine before setup installs anything; tests
// replace it.
var prerequisites = doctor.Prerequisites

// heading writes the title of one step of setup.
func heading(w io.Writer, title string) {
	ui.New(w).Heading(title)
}

// setupCaspian prepares the machine, step by step.
func setupCaspian(cmd *cobra.Command, g *globals, memory string, user config.User) error {
	out := cmd.OutOrStdout()
	home, err := g.home()
	if err != nil {
		return err
	}
	// What the machine lacks is checked first, so nothing is installed on a
	// machine that cannot run Caspian yet.
	heading(out, "This machine")
	var missing []doctor.Finding
	for _, f := range prerequisites() {
		if f.Level == doctor.Failure {
			missing = append(missing, f)
		}
	}
	p := ui.New(out)
	if len(missing) > 0 {
		p.Line("Caspian needs these first; nothing was installed:")
		for _, f := range missing {
			// As in doctor: the fix is the point, so it is not dimmed.
			p.Status(ui.Red, "missing", f.Check+"  "+p.Commands(f.Detail), "")
		}
		p.Line("Then run `caspian setup` again.")
		return exitCode(1)
	}
	p.Status(ui.Green, "ok", "KVM and virtiofsd", "")

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	manifest, err := selfupdate.Current()
	if err != nil {
		return err
	}
	if manifest.Development() {
		return errors.New("this development build has no component manifest; run setup from a release")
	}

	heading(out, "Components")
	src := selfupdate.DefaultSource()
	if dir := filepath.Dir(exe); selfupdate.IsReleaseFolder(dir) {
		if src, err = selfupdate.LocalSource(dir); err != nil {
			return err
		}
		p.Note("from the release folder " + dir)
	}
	if err := selfupdate.Ensure(cmd.Context(), home, src, manifest, out); err != nil {
		return err
	}
	p.Step("Installed", "the components of caspian "+version, "verified")

	heading(out, "The binary")
	target := home.InstalledBinary()
	_, err = os.Stat(target)
	replaces := err == nil && exe != target
	if err := installBinary(exe, target); err != nil {
		return err
	}
	p.Step("Installed", "caspian", "as "+home.Short(target))
	if replaces {
		cleanUpAfterUpdate(cmd, target)
	}
	if err := offerPath(cmd, home); err != nil {
		return err
	}
	if err := installCompletion(cmd.Root(), home); err != nil {
		return err
	}
	p.Step("Installed", "shell completion", "bash, zsh and fish; new shells complete caspian's commands and names")
	if err := config.WriteSchemas(home); err != nil {
		return err
	}
	p.Step("Installed", "the schemas of the configuration files", "in "+home.Short(home.Schemas())+", for editors")
	if err := caspian.WriteDocumentation(home.Dir); err != nil {
		return err
	}
	p.Step("Installed", "the documentation", "in "+home.Short(home.Dir)+"; start with README.md")

	heading(out, "Memory for the VMs")
	if err := ensureMemoryLimit(cmd, home, memory); err != nil {
		return err
	}

	heading(out, "Your name and email")
	if err := ensureUser(cmd, home, user); err != nil {
		return err
	}

	heading(out, "SSH")
	if err := ssh.WriteConfig(home, target); err != nil {
		return err
	}
	if err := offerInclude(cmd, home); err != nil {
		return err
	}
	if ssh.HasInclude(home) {
		p.Status(ui.Green, "ok", "~/.ssh/config", "includes Caspian's SSH configuration")
	}

	heading(out, "Checks")
	limit, err := config.HostMemoryLimit(home)
	if err != nil {
		return err
	}
	// Only what needs attention; `caspian doctor` shows every check.
	findings := doctor.Run(home, manifest, limit)
	var attention []doctor.Finding
	for _, f := range findings {
		if f.Level != doctor.OK {
			attention = append(attention, f)
		}
	}
	passed := doctor.Print(out, attention)
	if len(attention) == 0 {
		p.Status(ui.Green, "ok", fmt.Sprintf("all %d checks", len(findings)), "`caspian doctor` shows them")
	}

	heading(out, "Where Caspian keeps its files")
	paths, err := config.HostPaths(home)
	if err != nil {
		return err
	}
	for _, place := range caspianPlaces(home, paths) {
		p.Line("  " + home.Short(place))
	}
	p.Line("  ~/.ssh/config: the Include line, if you added it")
	p.Line("  ~/.bashrc or ~/.zshrc: the PATH lines, if you added them, and zsh's completion lines")
	for _, file := range []string{"bash", "zsh", "fish"} {
		p.Line("  " + home.Short(home.CompletionFiles()[file]) + ": " + file + "'s completion")
	}
	p.Note("`caspian setup --remove` deletes them.")
	p.Line("")
	if !passed {
		p.Error(ui.WithHelp(errors.New("a check failed"),
			"run the command it names (it may need root), then `caspian setup` again"))
		return exitCode(1)
	}
	p.Done("Caspian is ready: in a project's setup repository, run `caspian init`, then `caspian create main`.")
	return nil
}

// installBinary copies the running binary to target, unless it is target.
func installBinary(exe, target string) error {
	if a, err := os.Stat(exe); err == nil {
		if b, err := os.Stat(target); err == nil && os.SameFile(a, b) {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	return state.WriteFile(target, data, 0o755)
}

// pathBlock is what setup adds to the shell's startup file: ~/.local/bin on
// PATH, once, between markers that `setup --remove` finds.
const pathBlock = `# Added by caspian setup: its binary in ~/.local/bin
case ":$PATH:" in *":$HOME/.local/bin:"*) ;; *) export PATH="$HOME/.local/bin:$PATH" ;; esac
# End of caspian setup
`

// shellStartup returns the startup file of the user's shell that setup may
// change: ~/.bashrc for bash, ~/.zshrc for zsh, or "" for another shell.
func shellStartup(home state.Home) string {
	switch filepath.Base(os.Getenv("SHELL")) {
	case "bash":
		return home.Bashrc()
	case "zsh":
		return home.Zshrc()
	}
	return ""
}

// offerPath makes sure the user can run `caspian`: when ~/.local/bin is not
// on PATH, it asks, on a terminal, to add it to the shell's startup file
// (yes by default), and otherwise says what to add.
func offerPath(cmd *cobra.Command, home state.Home) error {
	out := cmd.OutOrStdout()
	bin := home.LocalBin()
	if onPath(bin) {
		return nil
	}
	startup := shellStartup(home)
	data, _ := os.ReadFile(startup)
	if startup != "" && strings.Contains(string(data), pathBlock) {
		ui.New(out).Status(ui.Green, "ok", "~/.local/bin on PATH", "in "+home.Short(startup)+
			"; open a new terminal, or run `export PATH=\"$HOME/.local/bin:$PATH\"`")
		return nil
	}
	in, ok := terminalFile(cmd.InOrStdin())
	if startup == "" || !ok {
		_, _ = fmt.Fprintln(out, "~/.local/bin is not on your PATH: add this line to your shell's startup file\n"+
			"    export PATH=\"$HOME/.local/bin:$PATH\"")
		return nil
	}
	add, err := askYesNo(cmd.Context(), in, out, fmt.Sprintf("~/.local/bin is not on your PATH, so the shell does "+
		"not find caspian. Add it in %s?", home.Short(startup)), true)
	if err != nil {
		return err
	}
	if !add {
		_, _ = fmt.Fprintln(out, "Not added: run caspian as ~/.local/bin/caspian, or add ~/.local/bin to PATH yourself.")
		return nil
	}
	if err := addBlock(startup, pathBlock); err != nil {
		return err
	}
	p := ui.New(out)
	p.Step("Added", "~/.local/bin to PATH", "in "+home.Short(startup))
	p.Note("New terminals find caspian; in this one, run `export PATH=\"$HOME/.local/bin:$PATH\"`")
	return nil
}

// addBlock appends a marked block, such as pathBlock, to a startup file,
// once.
func addBlock(startup, block string) error {
	data, err := os.ReadFile(startup)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if strings.Contains(string(data), block) {
		return nil
	}
	f, err := os.OpenFile(startup, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	text := block
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		text = "\n" + text
	}
	if _, err := f.WriteString("\n" + text); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// removeBlock takes a block, and the blank line before it, out of a
// startup file; it reports whether it was there.
func removeBlock(startup, block string) (bool, error) {
	data, err := os.ReadFile(startup)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !strings.Contains(string(data), block) {
		return false, err
	}
	text := strings.Replace(string(data), "\n"+block, "", 1)
	text = strings.Replace(text, block, "", 1)
	info, err := os.Stat(startup)
	if err != nil {
		return false, err
	}
	return true, os.WriteFile(startup, []byte(text), info.Mode().Perm())
}

// onPath reports whether dir is on $PATH.
func onPath(dir string) bool {
	for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.Clean(entry) == filepath.Clean(dir) {
			return true
		}
	}
	return false
}

// proposedLimit is the limits.memory that setup proposes for a machine with this much memory: all
// but 4 GB, which stay with the host, and never less than half of it, nor less than 2 GB. Memory
// that the VMs do not use stays with the host anyway.
func proposedLimit(machine int64) string {
	gb := machine >> 30
	return fmt.Sprintf("%dGB", max(gb-4, gb/2, 2))
}

// ensureMemoryLimit writes limits.memory into host.yaml when it has none:
// the --memory value, or the answer to a question on a terminal. Caspian never
// picks it alone; Enter accepts the value the question shows.
func ensureMemoryLimit(cmd *cobra.Command, home state.Home, memory string) error {
	out := cmd.OutOrStdout()
	limit, err := config.HostMemoryLimit(home)
	if err != nil {
		return err
	}
	if limit > 0 && memory == "" {
		ui.New(out).Status(ui.Green, "ok", "limits.memory = "+scheduler.Size(limit), "in "+home.Short(home.HostFile()))
		return nil
	}
	if limit > 0 {
		return fmt.Errorf("%s already sets limits.memory; change it there", home.Short(home.HostFile()))
	}
	if memory == "" {
		machine, err := scheduler.MachineMemory()
		if err != nil {
			return err
		}
		suggestion := proposedLimit(machine)
		in, ok := terminalFile(cmd.InOrStdin())
		if !ok {
			_, _ = fmt.Fprintf(out, "limits.memory is not set: run `caspian setup --memory <size>`, such as %s "+
				"(this machine has %s)\n", suggestion, scheduler.Size(machine))
			return nil
		}
		_, _ = fmt.Fprintf(out, "How much memory may Caspian's VMs use together? This machine has %s. [%s] ",
			scheduler.Size(machine), suggestion)
		answer, err := readLine(cmd.Context(), in)
		if err != nil {
			return err
		}
		memory = strings.TrimSpace(answer)
		if memory == "" {
			memory = suggestion
		}
	}
	if err := config.SetMemoryLimit(home, memory); err != nil {
		return err
	}
	ui.New(out).Step("Set", fmt.Sprintf("limits.memory = %q", memory), "in "+home.Short(home.HostFile()))
	return nil
}

// ensureUser writes into host.yaml what it lacks of the developer's name and
// email, which Git in the VMs commits with: the --name and --email values, or
// the answers to two questions on a terminal, which propose those of Git's
// own configuration on this machine. Caspian never picks them alone. Without
// a terminal setup goes on and says what to run, as for limits.memory.
func ensureUser(cmd *cobra.Command, home state.Home, given config.User) error {
	p := ui.New(cmd.OutOrStdout())
	file := home.Short(home.HostFile())
	user, err := config.HostUser(home)
	if err != nil {
		return err
	}
	for _, part := range []struct{ key, has, given string }{
		{"user.name", user.Name, given.Name}, {"user.email", user.Email, given.Email},
	} {
		if part.has != "" && part.given != "" {
			return fmt.Errorf("%s already sets %s; change it there", file, part.key)
		}
	}
	if user.Name != "" && user.Email != "" {
		p.Status(ui.Green, "ok", userText(user), "in "+file)
		return nil
	}
	// What the options leave open is asked for, on a terminal.
	added := given
	known := config.User{Name: cmp.Or(user.Name, given.Name), Email: cmp.Or(user.Email, given.Email)}
	if in, ok := terminalFile(cmd.InOrStdin()); ok && (known.Name == "" || known.Email == "") {
		answers, err := askUser(cmd.Context(), in, cmd.OutOrStdout(), known, hostGitUser(cmd.Context()))
		if err != nil {
			return err
		}
		added = config.User{Name: cmp.Or(given.Name, answers.Name), Email: cmp.Or(given.Email, answers.Email)}
	}
	if added != (config.User{}) {
		if err := config.SetUser(home, added); err != nil {
			return err
		}
		user = config.User{Name: cmp.Or(user.Name, added.Name), Email: cmp.Or(user.Email, added.Email)}
		p.Step("Set", "user = "+userText(user), "in "+file)
	}
	var keys, options []string
	if user.Name == "" {
		keys, options = append(keys, "user.name"), append(options, "--name <name>")
	}
	if user.Email == "" {
		keys, options = append(keys, "user.email"), append(options, "--email <email>")
	}
	if len(keys) > 0 {
		p.Line(fmt.Sprintf("%s not set: run `caspian setup %s`, for Git's commits in the VMs",
			strings.Join(keys, " and "), strings.Join(options, " ")))
	}
	return nil
}

// caspianPlaces returns every place Caspian keeps its files on this machine.
func caspianPlaces(home state.Home, paths state.Paths) []string {
	return []string{home.InstalledBinary(), home.Dir, paths.State, paths.Cache, paths.Run}
}

// ownFolder reports whether --remove may delete a place: Caspian's own
// folders and binary; a paths folder chosen in host.yaml that is not named
// caspian may hold other files.
func ownFolder(home state.Home, place string) bool {
	return place == home.Dir || place == home.InstalledBinary() || filepath.Base(place) == "caspian"
}

// removeCaspian deletes every place Caspian keeps its files, after the typed
// word caspian unless force; it refuses while a VM runs.
func removeCaspian(cmd *cobra.Command, g *globals, force bool) error {
	out := cmd.ErrOrStderr()
	home, err := g.home()
	if err != nil {
		return err
	}
	paths, err := config.HostPaths(home)
	if err != nil {
		return err
	}
	running, err := scheduler.Running(paths.Run)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(running) > 0 {
		var names []string
		for _, s := range running {
			names = append(names, s.Name)
		}
		return fmt.Errorf("these still run: %s; stop them first", strings.Join(names, ", "))
	}
	_, _ = fmt.Fprintln(out, "Caspian keeps its files in:")
	for _, place := range caspianPlaces(home, paths) {
		_, _ = fmt.Fprintln(out, "    "+home.Short(place))
	}
	if err := confirmName(cmd, force, "program", "caspian",
		"delete them, with every org's configuration and secrets, instances, images and caches"); err != nil {
		return err
	}
	if _, err := ssh.RemoveInclude(home); err != nil {
		return err
	}
	for _, startup := range []string{home.Bashrc(), home.Zshrc()} {
		if _, err := removeBlock(startup, pathBlock); err != nil {
			return err
		}
	}
	if err := removeCompletion(home); err != nil {
		return err
	}
	for _, place := range caspianPlaces(home, paths) {
		if !ownFolder(home, place) {
			ui.New(out).Warn("kept "+place, "it is not a folder of Caspian's own; delete it yourself")
			continue
		}
		if err := os.RemoveAll(place); err != nil {
			return err
		}
	}
	ui.New(cmd.OutOrStdout()).Done("Caspian is removed")
	return nil
}
