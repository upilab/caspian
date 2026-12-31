// Shell completion.
//
// `caspian completion bash|zsh|fish` prints the script, which `caspian setup` installs, and the
// commands complete names through Cobra's hidden __complete command.
//
// Key responsibilities:
//
//   - Names: instances, projects, orgs, secrets and images, read from the same folders
//     `caspian status` reads, each by its shortest unique name; "<instance>:" for paths in an
//     instance.
//   - Installation: the scripts where bash, zsh and fish load them by themselves, and a block in
//     ~/.zshrc that puts zsh's folder on fpath; `setup --remove` takes them out again.

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"caspian/internal/cli"
	"caspian/internal/config"
	"caspian/internal/image"
	"caspian/internal/instance"
	"caspian/internal/secrets"
	"caspian/internal/state"
)

// newCompletionCommands builds `caspian completion bash|zsh|fish`.
func newCompletionCommands(root *cobra.Command) []*cobra.Command {
	var commands []*cobra.Command

	completionCmd := &cobra.Command{
		Use:    "completion",
		Short:  "Print the shell completion script (caspian setup installs it)",
		Hidden: true,
	}

	bashCmd := &cobra.Command{
		Use:   "bash",
		Short: "Print the completion script for bash",
		Args:  cli.ExactArgs(0),
		RunE:  func(c *cobra.Command, _ []string) error { return root.GenBashCompletionV2(c.OutOrStdout(), true) },
	}
	completionCmd.AddCommand(bashCmd)

	zshCmd := &cobra.Command{
		Use:   "zsh",
		Short: "Print the completion script for zsh",
		Args:  cli.ExactArgs(0),
		RunE:  func(c *cobra.Command, _ []string) error { return root.GenZshCompletion(c.OutOrStdout()) },
	}
	completionCmd.AddCommand(zshCmd)

	fishCmd := &cobra.Command{
		Use:   "fish",
		Short: "Print the completion script for fish",
		Args:  cli.ExactArgs(0),
		RunE:  func(c *cobra.Command, _ []string) error { return root.GenFishCompletion(c.OutOrStdout(), true) },
	}
	completionCmd.AddCommand(fishCmd)

	commands = append(commands, completionCmd)

	return commands
}

// completer answers a command's completion of one argument.
type completer func(args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective)

// addCompletions attaches name completion to the commands that take names,
// by their path under caspian.
func addCompletions(root *cobra.Command) {
	instances := firstArg(instanceCompletions)
	for path, complete := range map[string]completer{
		"start": instances, "stop": instances, "restart": instances, "rm": instances, "recreate": instances,
		"shell": instances, "logs": instances, "net log": instances,
		"status":      firstArg(statusCompletions),
		"create":      firstArg(createCompletions),
		"image build": firstArg(projectCompletions),
		"image rm":    firstArg(imageCompletions),
		"org base":    firstArg(orgCompletions),
		"org rm":      firstArg(orgCompletions),
		"project rm":  firstArg(projectCompletions),
		"secret ls":   firstArg(orgCompletions),
		"secret set":  secretSetCompletions,
		"secret rm":   secretCompletions,
		"fs ls":       remoteArg,
		"fs cat":      remoteArg,
		"fs mount":    remoteArg,
		"fs umount":   remoteArg,
		"fs cp":       remoteOrFileCompletions,
	} {
		cmd, _, err := root.Find(strings.Fields(path))
		if err != nil || cmd == root {
			panic("completion for a missing command: " + path)
		}
		complete := complete
		cmd.ValidArgsFunction = func(_ *cobra.Command, args []string, toComplete string) ([]cobra.Completion,
			cobra.ShellCompDirective) {
			return complete(args, toComplete)
		}
	}
}

// firstArg completes the first argument only.
func firstArg(names func() []cobra.Completion) completer {
	return func(args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return names(), cobra.ShellCompDirectiveNoFileComp
	}
}

// machine returns Caspian's home and this machine's paths; ok is false when
// they cannot be read, and completion then offers nothing.
func machine() (state.Home, state.Paths, bool) {
	home, err := state.DefaultHome()
	if err != nil {
		return state.Home{}, state.Paths{}, false
	}
	paths, err := config.HostPaths(home)
	return home, paths, err == nil
}

// shortestName returns the shortest name that means one instance: its name,
// project.name, or its full name.
func shortestName(paths state.Paths, id instance.ID) string {
	for _, name := range []string{id.Name, id.Project + "." + id.Name} {
		if found, err := instance.Find(paths, name); err == nil && len(found) == 1 && found[0] == id {
			return name
		}
	}
	return id.String()
}

// instanceCompletions offers each instance by its shortest name and its full
// name, described by its state and image.
func instanceCompletions() []cobra.Completion {
	home, paths, ok := machine()
	if !ok {
		return nil
	}
	statuses, err := instance.AllStatuses(home, paths)
	if err != nil {
		return nil
	}
	var names []cobra.Completion
	for _, s := range statuses {
		state := "stopped"
		switch {
		case s.Ready:
			state = "running"
		case s.Running:
			state = "booting"
		}
		about := state + " · " + s.Record.Image
		id := s.Record.ID()
		names = append(names, cobra.CompletionWithDesc(shortestName(paths, id), about))
		if short := shortestName(paths, id); short != id.String() {
			names = append(names, cobra.CompletionWithDesc(id.String(), about))
		}
	}
	return names
}

// projectNames returns each project by its shortest name: its name, or
// org.name when another org has a project of that name.
func projectNames(paths state.Paths) []string {
	projects, err := instance.Projects(paths, "")
	if err != nil {
		return nil
	}
	var names []string
	for _, p := range projects {
		if same, err := instance.Projects(paths, p[1]); err == nil && len(same) == 1 {
			names = append(names, p[1])
		} else {
			names = append(names, p[0]+"."+p[1])
		}
	}
	return names
}

// projectCompletions offers the projects.
func projectCompletions() []cobra.Completion {
	_, paths, ok := machine()
	if !ok {
		return nil
	}
	var names []cobra.Completion
	for _, name := range projectNames(paths) {
		names = append(names, cobra.CompletionWithDesc(name, "project"))
	}
	return names
}

// createCompletions offers "<project>." to start a new instance's name from
// anywhere.
func createCompletions() []cobra.Completion {
	_, paths, ok := machine()
	if !ok {
		return nil
	}
	var names []cobra.Completion
	for _, name := range projectNames(paths) {
		names = append(names, name+".")
	}
	return names
}

// orgNames returns the orgs: their folders, and the orgs of known projects.
func orgNames(home state.Home, paths state.Paths) []string {
	orgs, _ := config.Orgs(home)
	projects, _ := instance.Projects(paths, "")
	for _, p := range projects {
		if !slices.Contains(orgs, p[0]) {
			orgs = append(orgs, p[0])
		}
	}
	slices.Sort(orgs)
	return orgs
}

// orgCompletions offers the orgs.
func orgCompletions() []cobra.Completion {
	home, paths, ok := machine()
	if !ok {
		return nil
	}
	var names []cobra.Completion
	for _, org := range orgNames(home, paths) {
		names = append(names, cobra.CompletionWithDesc(org, "org"))
	}
	return names
}

// statusCompletions offers what `caspian status <name>` shows: orgs, projects and
// instances.
func statusCompletions() []cobra.Completion {
	return slices.Concat(orgCompletions(), projectCompletions(), instanceCompletions())
}

// imageCompletions offers the stored images, org/name:version.
func imageCompletions() []cobra.Completion {
	_, paths, ok := machine()
	if !ok {
		return nil
	}
	infos, err := image.Store{Paths: paths}.List()
	if err != nil {
		return nil
	}
	var refs []cobra.Completion
	for _, info := range infos {
		refs = append(refs, cobra.CompletionWithDesc(info.Ref().String(), fmt.Sprintf("%d MB", info.Size>>20)))
	}
	return refs
}

// secretCompletions offers the orgs, then the secrets of the org named.
func secretCompletions(args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	switch len(args) {
	case 0:
		return orgCompletions(), cobra.ShellCompDirectiveNoFileComp
	case 1:
		home, _, ok := machine()
		if !ok {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		store, err := secrets.Load([]secrets.Folder{{Path: home.OrgSecrets(args[0])}})
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var names []cobra.Completion
		for _, s := range store.Secrets {
			names = append(names, s.Name)
		}
		return names, cobra.ShellCompDirectiveNoFileComp
	}
	return nil, cobra.ShellCompDirectiveNoFileComp
}

// secretSetCompletions offers the org, then the names of the secrets that the org's projects use
// and that are not stored yet, the project in the current folder and those Caspian knows, then
// the names the org's folder already holds, to set one again.
func secretSetCompletions(args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) != 1 {
		return secretCompletions(args, "")
	}
	home, paths, ok := machine()
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var dirs []string
	if dir, err := os.Getwd(); err == nil {
		dirs = append(dirs, dir)
	}
	projects, _ := instance.Projects(paths, "")
	for _, p := range projects {
		if dir, err := instance.ProjectFolder(paths, p[0], p[1]); err == nil && p[0] == args[0] {
			dirs = append(dirs, dir)
		}
	}
	var names []cobra.Completion
	seen := map[string]bool{}
	for _, dir := range dirs {
		all, err := config.LoadAll(config.Options{Dir: dir, Home: home})
		if err != nil {
			continue
		}
		for _, merged := range all {
			store, err := secrets.ProjectFolders(merged.Config)
			if err != nil || merged.Config.Org != args[0] {
				continue
			}
			for _, name := range store.Missing(merged.Config.SecretReferences()) {
				if !seen[name] {
					seen[name] = true
					names = append(names, cobra.CompletionWithDesc(name, "used by "+merged.Config.Project.Name+
						", not stored yet"))
				}
			}
		}
	}
	stored, _ := secretCompletions(args, "")
	for _, name := range stored {
		if !seen[name] {
			names = append(names, cobra.CompletionWithDesc(name, "stored"))
		}
	}
	return names, cobra.ShellCompDirectiveNoFileComp
}

// remoteCompletions offers "<instance>:" for a path in an instance; the
// path itself is inside the VM and not completed.
func remoteCompletions() []cobra.Completion {
	var names []cobra.Completion
	for _, c := range instanceCompletions() {
		name, about, _ := strings.Cut(c, "\t")
		names = append(names, cobra.CompletionWithDesc(name+":", about))
	}
	return names
}

// remoteArg completes the first argument with "<instance>:", with no space
// after it, so the path follows.
func remoteArg(args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return remoteCompletions(), cobra.ShellCompDirectiveNoSpace | cobra.ShellCompDirectiveNoFileComp
}

// remoteOrFileCompletions completes `fs cp`: an instance's "<name>:" or a
// file on the host, for either argument.
func remoteOrFileCompletions(args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 1 || strings.Contains(toComplete, "/") || strings.HasPrefix(toComplete, ".") {
		return nil, cobra.ShellCompDirectiveDefault
	}
	return remoteCompletions(), cobra.ShellCompDirectiveNoSpace
}

// The first and last lines of the zsh block, by which it is found again
// whatever folder it named when it was written.
const (
	zshBlockStart = "# Added by caspian setup: completion for caspian"
	zshBlockEnd   = "# End of caspian completion"
)

// zshCompletionBlock puts the zsh completion folder on fpath in ~/.zshrc;
// when compinit ran before it, it also loads the completion directly.
func zshCompletionBlock(home state.Home) string {
	return zshBlockStart + "\n" +
		"fpath=(" + filepath.Dir(home.CompletionFiles()["zsh"]) + " $fpath)\n" +
		"(( $+functions[compdef] )) && autoload -Uz _caspian && compdef _caspian caspian\n" +
		zshBlockEnd + "\n"
}

// removeZshBlock removes every zsh completion block from ~/.zshrc by its
// first and last lines, so a block written with other XDG folders goes too.
func removeZshBlock(home state.Home) error {
	zshrc := home.Zshrc()
	data, err := os.ReadFile(zshrc)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	text := string(data)
	for {
		start := strings.Index(text, zshBlockStart+"\n")
		end := strings.Index(text, zshBlockEnd+"\n")
		if start < 0 || end < start {
			break
		}
		// As removeBlock: the block, and the blank line addBlock put before it.
		block := text[start : end+len(zshBlockEnd)+1]
		if strings.Contains(text, "\n"+block) {
			text = strings.Replace(text, "\n"+block, "", 1)
		} else {
			text = strings.Replace(text, block, "", 1)
		}
	}
	if text == string(data) {
		return nil
	}
	info, err := os.Stat(zshrc)
	if err != nil {
		return err
	}
	return os.WriteFile(zshrc, []byte(text), info.Mode().Perm())
}

// installCompletion writes the completion scripts for bash, zsh and fish,
// and adds the zsh block to ~/.zshrc for a zsh user.
func installCompletion(root *cobra.Command, home state.Home) error {
	for shell, path := range home.CompletionFiles() {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		f, err := os.Create(path)
		if err != nil {
			return err
		}
		switch shell {
		case "bash":
			err = root.GenBashCompletionV2(f, true)
		case "zsh":
			err = root.GenZshCompletion(f)
		case "fish":
			err = root.GenFishCompletion(f, true)
		}
		if err := f.Close(); err != nil {
			return err
		}
		if err != nil {
			return err
		}
	}
	zshrc := home.Zshrc()
	if _, err := os.Stat(zshrc); err == nil || filepath.Base(os.Getenv("SHELL")) == "zsh" {
		// One block: an older one, perhaps naming other folders, goes first.
		if err := removeZshBlock(home); err != nil {
			return err
		}
		return addBlock(zshrc, zshCompletionBlock(home))
	}
	return nil
}

// removeCompletion removes what installCompletion added, where the XDG
// folders put it now and where their defaults put it.
func removeCompletion(home state.Home) error {
	defaults := home.DefaultCompletionFiles()
	for _, list := range []map[string]string{home.CompletionFiles(), defaults} {
		for _, path := range list {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return removeZshBlock(home)
}
