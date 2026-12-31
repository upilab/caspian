// The `caspian fs` commands: ls, cat, cp, mount and umount.
//
// An instance's files are written <name>:<path>.
//
// Key responsibilities:
//
//   - Files: ls, cat and cp over the instance's SSH, with ssh's and scp's exit code as caspian's.
//   - Mounts: mount and umount with SSHFS, and the list of every instance's mounts.

package main

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"caspian/internal/cli"
	"caspian/internal/config"
	"caspian/internal/instance"
	"caspian/internal/ssh"
	"caspian/internal/ui"
)

// remotePattern matches the instance part of <name>:<path>: any of an
// instance's names (see names.go), or nothing for the instance a command
// without a name means, as in :/work. A local path with a colon can start
// with ./ instead.
var remotePattern = regexp.MustCompile(`^([a-z0-9][a-z0-9_-]*(\.[a-z0-9][a-z0-9_-]*){0,2})?:`)

// remote is an instance path: the instance's full SSH name and the path in it.
type remote struct {
	host string
	path string
}

// parseRemote reads <name>:<path>; ok is false for a local path.
func parseRemote(g *globals, arg string, out io.Writer) (remote, bool, error) {
	if !remotePattern.MatchString(arg) {
		return remote{}, false, nil
	}
	name, path, _ := strings.Cut(arg, ":")
	_, id, err := findInstance(g, name, out)
	if err != nil {
		return remote{}, false, err
	}
	return remote{host: id.FullSSHName(), path: path}, true, nil
}

// mustBeRemote reads an argument that must be <name>:<path>.
func mustBeRemote(g *globals, arg string, out io.Writer) (remote, error) {
	r, ok, err := parseRemote(g, arg, out)
	if err == nil && !ok {
		err = cli.Usage(fmt.Errorf("%q: want <name>:<path>, such as main:/work", arg))
	}
	return r, err
}

// runTool runs ssh or scp on the command's terminal and returns its exit
// code as caspian's: the tool has already said what went wrong.
func runTool(cmd *cobra.Command, tool *exec.Cmd) error {
	tool.Stdin, tool.Stdout, tool.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	err := tool.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exitCode(exit.ExitCode())
	}
	return err
}

// newFsCommands builds `caspian fs`.
func newFsCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	fsCmd := &cobra.Command{Use: "fs", Short: "List, copy, show and mount the files of instances (<name>:<path>)"}

	lsCmd := &cobra.Command{
		Use:   "ls <name>:<path>",
		Short: "List a folder of an instance",
		Args:  cli.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := mustBeRemote(g, args[0], cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			h, err := g.home()
			if err != nil {
				return err
			}
			return runTool(cmd, ssh.Command(h, r.host, "ls", "-la", "--", pathOrHome(r.path)))
		},
	}
	fsCmd.AddCommand(lsCmd)

	catCmd := &cobra.Command{
		Use:   "cat <name>:<path>",
		Short: "Print a file of an instance",
		Args:  cli.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := mustBeRemote(g, args[0], cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			h, err := g.home()
			if err != nil {
				return err
			}
			return runTool(cmd, ssh.Command(h, r.host, "cat", "--", r.path))
		},
	}
	fsCmd.AddCommand(catCmd)

	cpCmd := &cobra.Command{
		Use:   "cp <src> <dst>",
		Short: "Copy files and folders to, from or between instances (<name>:<path> or a local path)",
		Args:  cli.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var paths [2]string
			instances := 0
			for i, arg := range args {
				r, ok, err := parseRemote(g, arg, cmd.ErrOrStderr())
				if err != nil {
					return err
				}
				paths[i] = arg
				if ok {
					paths[i] = r.host + ":" + r.path
					instances++
				}
			}
			if instances == 0 {
				return cli.Usage(errors.New("one side of fs cp must be <name>:<path>"))
			}
			h, err := g.home()
			if err != nil {
				return err
			}
			return runTool(cmd, ssh.Copy(h, paths[0], paths[1]))
		},
	}
	fsCmd.AddCommand(cpCmd)

	mountCmd := &cobra.Command{
		Use: "mount [<name>:<path> [dir]]",
		Short: "Mount a folder of an instance with SSHFS (default: ~/.caspian/mounts/<org>/<project>/<name>/" +
			"<path>); without arguments, list the mounts",
		Args: cli.MaxArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return listMounts(cmd, g)
			}
			m, id, folder, err := instanceFolder(g, args[0], cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			dir := ""
			if len(args) == 2 {
				dir = args[1]
			}
			// The mount starts a stopped instance, and says so on standard error.
			m.Out = cmd.ErrOrStderr()
			dir, err = m.Mount(cmd.Context(), id, folder, dir)
			if err != nil {
				return err
			}
			ui.New(cmd.OutOrStdout()).Step("Mounted", id.String()+":"+folder, "at "+dir)
			return nil
		},
	}
	fsCmd.AddCommand(mountCmd)

	umountCmd := &cobra.Command{
		Use:   "umount <name>:<path>",
		Short: "Unmount a folder that fs mount mounted",
		Args:  cli.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			m, id, folder, err := instanceFolder(g, args[0], cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			dir, err := m.Unmount(id, folder)
			if err != nil {
				return err
			}
			ui.New(cmd.OutOrStdout()).Step("Unmounted", id.String()+":"+folder, "from "+dir)
			return nil
		},
	}
	fsCmd.AddCommand(umountCmd)

	commands = append(commands, fsCmd)

	return commands
}

// instanceFolder reads <name>:<path> for mount and umount: the project's
// manager, the instance and the folder, "." (dev's home) when empty.
func instanceFolder(g *globals, arg string, out io.Writer) (instance.Manager, instance.ID, string, error) {
	if !remotePattern.MatchString(arg) {
		err := cli.Usage(fmt.Errorf("%q: want <name>:<path>, such as main:/work", arg))
		return instance.Manager{}, instance.ID{}, "", err
	}
	name, folder, _ := strings.Cut(arg, ":")
	m, id, err := findInstance(g, name, out)
	return m, id, pathOrHome(folder), err
}

// listMounts prints the SSHFS mounts of every instance.
func listMounts(cmd *cobra.Command, g *globals) error {
	home, err := g.home()
	if err != nil {
		return err
	}
	paths, err := config.HostPaths(home)
	if err != nil {
		return err
	}
	mounts, err := instance.Mounts(paths)
	if err != nil {
		return err
	}
	for _, mount := range mounts {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s:%s  %s\n", mount.Instance, mount.Path, mount.Dir)
	}
	return nil
}

// pathOrHome returns the path, or "." (dev's home) when it is empty.
func pathOrHome(path string) string {
	if path == "" {
		return "."
	}
	return path
}
