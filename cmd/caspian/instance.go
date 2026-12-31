// The instance commands.
//
// Every command that takes an instance name finds its instance and its project's manager through
// names.go.
//
// Key responsibilities:
//
//   - Lifecycle: create, start, stop, rm, restart and recreate, with the typed name before what
//     cannot be undone.
//   - Inside: shell, logs and net log.
//   - SSH: the Include line, offered once, and the hidden ssh-proxy and ssh-known-hosts that ssh
//     runs; ssh-proxy starts a stopped instance and holds a connection to it.
//   - Host process: the hidden command that runs an instance's host process.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"caspian/internal/cli"
	"caspian/internal/config"
	"caspian/internal/instance"
	"caspian/internal/ssh"
	"caspian/internal/state"
	"caspian/internal/ui"
)

// newInstanceCommands builds the instance commands.
func newInstanceCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	var createMountFolders bool
	createCmd := &cobra.Command{
		Use:   "create [name]",
		Short: "Create an instance of the project, without starting it (builds the image if missing); main by default",
		Args:  cli.MaxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Without a name, the project's default instance, main, of the
			// setup repository in the current folder.
			name := config.MainInstance
			if len(args) == 1 {
				name = args[0]
			}
			m, id, err := newInstanceID(g, name, cmd.OutOrStdout())
			if err != nil {
				return err
			}
			m.CreateMountFolders = createMountFolders
			if err := m.Create(cmd.Context(), id); err != nil {
				return err
			}
			return offerInclude(cmd, m.Home)
		},
	}
	addCreateMountFoldersFlag(createCmd, &createMountFolders)
	commands = append(commands, createCmd)

	var startMountFolders bool
	startCmd := &cobra.Command{
		Use:   "start [name]",
		Short: "Start an existing instance in the background, or put a running one there, until stop",
		Args:  cli.MaxArgs(1),
		RunE: withInstance(g, func(cmd *cobra.Command, m instance.Manager, id instance.ID) error {
			m.CreateMountFolders = startMountFolders
			if err := m.Start(cmd.Context(), id); err != nil {
				return err
			}
			return offerInclude(cmd, m.Home)
		}),
	}
	addCreateMountFoldersFlag(startCmd, &startMountFolders)
	commands = append(commands, startCmd)

	sshProxyCmd := &cobra.Command{
		Use:    "ssh-proxy <host>",
		Short:  "Connect stdin and stdout to the SSH of the instance an SSH name means (ssh's ProxyCommand)",
		Hidden: true,
		Args:   cli.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return sshProxy(cmd, g, args[0])
		},
	}
	commands = append(commands, sshProxyCmd)

	sshKnownHostsCmd := &cobra.Command{
		Use:    "ssh-known-hosts <host>",
		Short:  "Print the host key of the instance an SSH name means (ssh's KnownHostsCommand)",
		Hidden: true,
		Args:   cli.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return sshKnownHosts(cmd, g, args[0])
		},
	}
	commands = append(commands, sshKnownHostsCmd)

	var stopNow bool
	stopCmd := &cobra.Command{
		Use: "stop [name]",
		Short: "Take an instance out of the background: it stops at once, or when its last connection closes; " +
			"its disks are kept",
		Args: cli.MaxArgs(1),
		RunE: withInstanceHow(g, lookup{tolerant: true}, func(cmd *cobra.Command, m instance.Manager, id instance.ID) error {
			return m.Stop(cmd.Context(), id, stopNow)
		}),
	}
	stopCmd.Flags().BoolVar(&stopNow, "now", false, "close the connections and stop the instance at once")
	commands = append(commands, stopCmd)

	var rmForce bool
	rmCmd := &cobra.Command{
		Use:   "rm <name>",
		Short: "Stop and remove an instance and its disks (the image is kept)",
		Args:  cli.ExactArgs(1),
		RunE: withInstanceHow(g, lookup{strict: true, tolerant: true}, func(cmd *cobra.Command, m instance.Manager,
			id instance.ID) error {
			if err := confirm(cmd, rmForce, id, "remove it with its disks"); err != nil {
				return err
			}
			return m.Delete(cmd.Context(), id)
		}),
	}
	rmCmd.Flags().BoolVar(&rmForce, "force", false, "do not ask for the instance name")
	commands = append(commands, rmCmd)

	var restartMountFolders, restartNow bool
	restartCmd := &cobra.Command{
		Use:   "restart [name]",
		Short: "stop --now + start (picks up kernel and hypervisor updates); refuses while connections are open",
		Args:  cli.MaxArgs(1),
		RunE: withInstance(g, func(cmd *cobra.Command, m instance.Manager, id instance.ID) error {
			m.CreateMountFolders = restartMountFolders
			return m.Restart(cmd.Context(), id, restartNow)
		}),
	}
	restartCmd.Flags().BoolVar(&restartNow, "now", false, "close the open connections")
	addCreateMountFoldersFlag(restartCmd, &restartMountFolders)
	commands = append(commands, restartCmd)

	var recreateForce, recreateMountFolders bool
	recreateCmd := &cobra.Command{
		Use:   "recreate [name]",
		Short: "Move an instance to the image version in caspian.yaml: new overlay, work.img kept",
		Args:  cli.MaxArgs(1),
		RunE: withInstanceHow(g, lookup{strict: true}, func(cmd *cobra.Command, m instance.Manager,
			id instance.ID) error {
			if err := confirm(cmd, recreateForce, id, "discard its changes outside /work and the home"); err != nil {
				return err
			}
			m.CreateMountFolders = recreateMountFolders
			return m.Recreate(cmd.Context(), id)
		}),
	}
	recreateCmd.Flags().BoolVar(&recreateForce, "force", false, "do not ask for the instance name")
	addCreateMountFoldersFlag(recreateCmd, &recreateMountFolders)
	commands = append(commands, recreateCmd)

	commands = append(commands, newStatusCommands(g)...)
	commands = append(commands, newShellCommands(g)...)
	commands = append(commands, newLogsCommands(g)...)
	commands = append(commands, newNetCommands(g)...)

	hostCmd := &cobra.Command{
		Use:    instance.HostCommand + " <state folder> <run folder>",
		Short:  "Run an instance's host process (started by caspian start)",
		Hidden: true,
		Args:   cli.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := g.home()
			if err != nil {
				return err
			}
			return instance.RunHost(cmd.Context(), home, args[0], args[1])
		},
	}
	commands = append(commands, hostCmd)

	return commands
}

// addCreateMountFoldersFlag adds --create-mount-folders to a command that
// starts an instance, with its value in value.
func addCreateMountFoldersFlag(cmd *cobra.Command, value *bool) {
	cmd.Flags().BoolVar(value, "create-mount-folders", false, "create the missing host folders of mounts")
}

// withInstance runs an instance command with the instance its optional name
// argument means (see names.go) and the manager of its project.
func withInstance(g *globals,
	run func(*cobra.Command, instance.Manager, instance.ID) error) func(*cobra.Command, []string) error {
	return withInstanceHow(g, lookup{}, run)
}

// withInstanceHow is withInstance with the lookup rules of a command.
func withInstanceHow(g *globals, how lookup,
	run func(*cobra.Command, instance.Manager, instance.ID) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		name := ""
		if len(args) > 0 {
			name = args[0]
		}
		m, id, err := findInstanceWith(g, name, cmd.OutOrStdout(), how)
		if err != nil {
			return err
		}
		return run(cmd, m, id)
	}
}

// offerInclude asks once, on a terminal, to add the Include line at the top
// of ~/.ssh/config, so `ssh <name>.caspian` and VS Code reach the instances.
// Without a terminal it only shows the line.
func offerInclude(cmd *cobra.Command, home state.Home) error {
	if ssh.HasInclude(home) || ssh.IncludeDeclined(home) {
		return nil
	}
	out := cmd.ErrOrStderr()
	in, ok := terminalFile(cmd.InOrStdin())
	if !ok {
		_, _ = fmt.Fprintf(out, "To reach instances by their SSH names, add this line at the top of ~/.ssh/config:\n"+
			"    %s\n", ssh.IncludeLine)
		return nil
	}
	add, err := askYesNo(cmd.Context(), in, out, fmt.Sprintf("To reach instances by their SSH names (ssh, VS Code "+
		"Remote-SSH), Caspian can add this line at the top of ~/.ssh/config:\n    %s\nAdd it?", ssh.IncludeLine), false)
	if err != nil {
		return err
	}
	if add {
		if err := ssh.AddInclude(home); err != nil {
			return err
		}
		ui.New(out).Step("Added", "the Include line", "to ~/.ssh/config")
		return nil
	}
	ui.New(out).Note("Not added; Caspian will not ask again, and `caspian doctor` shows the line.")
	return ssh.DeclineInclude(home)
}

// sshProxy connects stdin and stdout to the sshd of the instance that an SSH
// name means; ssh runs it as the ProxyCommand of ~/.caspian/ssh/config.
// sshKnownHosts prints the known_hosts line of the instance an SSH name
// means, for ssh's KnownHostsCommand; nothing when there is none, so ssh
// refuses the connection.
func sshKnownHosts(cmd *cobra.Command, g *globals, host string) error {
	home, err := g.home()
	if err != nil {
		return err
	}
	paths, err := config.HostPaths(home)
	if err != nil {
		return err
	}
	id, err := instance.FindBySSHName(paths, host)
	if err != nil {
		return nil //nolint:nilerr // ssh reports the unknown host; ssh-proxy says why
	}
	key, err := instance.HostKey(paths, id)
	if err != nil {
		return nil //nolint:nilerr // likewise: no key, no connection
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), ssh.KnownHostsLine(host, key))
	return err
}

// sshProxy is ssh's ProxyCommand for an instance's SSH name: it joins ssh's
// input and output to the instance's SSH server over the guest channel, until
// the guest closes the connection or Ctrl-C. It starts a stopped instance first,
// and is a connection to the instance while it runs. What it says goes to
// standard error, which ssh shows: standard output is the SSH session.
func sshProxy(cmd *cobra.Command, g *globals, host string) error {
	home, err := g.home()
	if err != nil {
		return err
	}
	paths, err := config.HostPaths(home)
	if err != nil {
		return err
	}
	id, err := instance.FindBySSHName(paths, host)
	if err != nil {
		return err
	}
	// `caspian fs mount` says that the session it starts is a mount.
	kind := instance.KindSSH
	if os.Getenv(instance.ConnectionEnv) == instance.KindMount {
		kind = instance.KindMount
	}
	held, err := instance.Connect(cmd.Context(), paths, id, kind, func() (instance.Manager, error) {
		m, _, err := findInstanceWith(g, id.String(), cmd.ErrOrStderr(), lookup{})
		return m, err
	})
	if err != nil {
		return err
	}
	defer func() { _ = held.Close() }()
	conn, err := instance.DialSSH(paths, id)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(cmd.Context(), func() { _ = conn.Close() })
	defer stop()
	// ssh's input goes to the guest until ssh closes it; the session ends
	// when the guest closes the connection.
	go func() {
		_, _ = io.Copy(conn, cmd.InOrStdin())
		if unix, ok := conn.(interface{ CloseWrite() error }); ok {
			_ = unix.CloseWrite()
		}
	}()
	_, err = io.Copy(cmd.OutOrStdout(), conn)
	return err
}

// confirm asks the user to type the instance's name before something that
// cannot be undone, unless force.
func confirm(cmd *cobra.Command, force bool, id instance.ID, what string) error {
	// The prompt names the instance in full, so the user sees which one.
	return confirmName(cmd, force, "instance", id.Name, what+" ("+id.String()+")")
}

// confirmName asks the user to type a name (of an instance or an org) before
// something that cannot be undone, unless force.
func confirmName(cmd *cobra.Command, force bool, kind, name, what string) error {
	if force {
		return nil
	}
	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "This will %s. Type the %s name (%s) to go on: ", what, kind, name)
	answer, err := readLine(cmd.Context(), cmd.InOrStdin())
	if err != nil {
		return err
	}
	if strings.TrimSpace(answer) != name {
		return errors.New("stopped: the name did not match")
	}
	return nil
}

// printStatuses writes the project's instances as a table.
func printStatuses(w io.Writer, g *globals) error {
	home, err := g.home()
	if err != nil {
		return err
	}
	paths, err := config.HostPaths(home)
	if err != nil {
		return err
	}
	statuses, err := instance.AllStatuses(home, paths)
	if err != nil {
		return err
	}
	instance.FillUsage(paths, statuses)
	p := ui.New(w)
	// The load and the occupied memory come after the older columns, and the ports stay last,
	// since an instance may have none or several.
	table := ui.Table{Header: []string{"INSTANCE", "STATE", "IMAGE", "CPU", "MEMORY", "BACKGROUND", "CONNECTIONS",
		"LOAD", "OCCUPIED", "PORTS"}, Right: map[int]bool{3: true, 4: true, 7: true, 8: true}}
	var running int
	var used int64
	var behind []string
	for _, s := range statuses {
		state := ui.Cell{Text: "stopped", Style: ui.Dim}
		switch {
		case s.Ready:
			state = ui.Cell{Text: "running", Style: ui.Green}
		case s.Running:
			state = ui.Cell{Text: "booting", Style: ui.Cyan}
		}
		if s.Running {
			running++
			used += s.MemoryNow()
		}
		// Markers only on a terminal: piped, the table stays plain for scripts.
		if p.Color() {
			state.Text = map[string]string{"running": "● ", "booting": "◐ ", "stopped": "○ "}[state.Text] + state.Text
		}
		img := ui.Cell{Text: s.Record.Image}
		if s.Behind {
			img = ui.Cell{Text: s.Record.Image + " (behind: " + s.Current + ")", Style: ui.Yellow}
			behind = append(behind, s.Record.ID().String())
		}
		var ports []string
		for _, port := range s.Ports {
			ports = append(ports, fmt.Sprintf("%d→127.0.0.1:%d", port.Guest, port.Host))
		}
		name := ui.Cell{Text: s.Record.ID().String()}
		if !s.Running {
			name.Style = ui.Dim
		}
		// A dash where there is no value keeps the columns apart for a script.
		background, connections, load, occupied := "-", "-", "-", "-"
		if s.Usage {
			occupied = humanBytes(s.Occupied)
			load = fmt.Sprintf("%d%%", s.LoadPercent())
		}
		if s.Swapped > 0 {
			occupied += " (" + humanBytes(s.Swapped) + " in swap)"
		}
		if s.Running {
			background = map[bool]string{true: "yes", false: "no"}[s.Background]
			if len(s.Connections) > 0 {
				connections = strings.Join(s.Connections, ",")
			}
		}
		table.Add(name, state, img, ui.Cell{Text: strconv.Itoa(s.CPU)}, flatMemory(s), ui.Cell{Text: background},
			ui.Cell{Text: connections}, ui.Cell{Text: load}, ui.Cell{Text: occupied},
			ui.Cell{Text: strings.Join(ports, " "), Style: ui.Command})
	}
	p.Write(table)
	// The totals and hints are for people; scripts read the table alone.
	if !p.Color() {
		return nil
	}
	return printTotals(w, home, 0, 0, statuses, behind)
}

// flatMemory is memoryText for the flat table: yellow for an instance that holds more than it was
// given.
func flatMemory(s instance.Status) ui.Cell {
	if s.Running && s.Over {
		return ui.Cell{Text: memoryText(s), Style: ui.Yellow}
	}
	return ui.Cell{Text: memoryText(s)}
}

// humanBytes writes a size for people: whole gigabytes, or megabytes below
// one gigabyte.
func humanBytes(n int64) string {
	if n >= 1<<30 && n%(1<<30) == 0 {
		return fmt.Sprintf("%d GB", n>>30)
	}
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%d MB", n>>20)
}

// newNetCommands builds `caspian net` and `net log`.
func newNetCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	netCmd := &cobra.Command{Use: "net", Short: "The instances' network"}

	var follow, suggest bool
	logCmd := &cobra.Command{
		Use:   "log [name]",
		Short: "Allowed and blocked connections with name, port and deciding rule",
		Args:  cli.MaxArgs(1),
		RunE: withInstance(g, func(cmd *cobra.Command, m instance.Manager, id instance.ID) error {
			return m.NetLog(cmd.Context(), id, cmd.OutOrStdout(), follow, suggest)
		}),
	}
	logCmd.Flags().BoolVarP(&follow, "follow", "f", false, "keep showing new connections")
	logCmd.Flags().BoolVar(&suggest, "suggest", false, "print the allow rules for the blocked names")
	netCmd.AddCommand(logCmd)

	commands = append(commands, netCmd)

	return commands
}

// newShellCommands builds `caspian shell [name] [-- command]`.
func newShellCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	shellCmd := &cobra.Command{
		Use:   "shell [name] [-- command]",
		Short: "Open a login shell in /work, or run a command there (-- command); starts a stopped instance",
		RunE: func(cmd *cobra.Command, args []string) error {
			before := args
			var command []string
			if dash := cmd.ArgsLenAtDash(); dash >= 0 {
				before, command = args[:dash], args[dash:]
			}
			if len(before) > 1 || (cmd.ArgsLenAtDash() >= 0 && len(command) == 0) {
				return cli.Usage(errors.New("usage: caspian shell [name] [-- command]"))
			}
			return withInstance(g, func(cmd *cobra.Command, m instance.Manager, id instance.ID) error {
				// The shell starts a stopped instance, and says so on standard error:
				// standard output is the command's.
				m.Out = cmd.ErrOrStderr()
				code, err := m.Shell(cmd.Context(), id, command, os.Stdin, os.Stdout, os.Stderr)
				if err != nil {
					return err
				}
				if code != 0 {
					return exitCode(code)
				}
				return nil
			})(cmd, before)
		},
	}
	commands = append(commands, shellCmd)

	return commands
}

// newLogsCommands builds `caspian logs [name]`.
func newLogsCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	var lines int
	logsCmd := &cobra.Command{
		Use:   "logs [name]",
		Short: "The hypervisor, caspian-init and service-proxy logs of an instance",
		Args:  cli.MaxArgs(1),
		RunE: withInstanceHow(g, lookup{tolerant: true}, func(cmd *cobra.Command, m instance.Manager, id instance.ID) error {
			return m.Logs(id, cmd.OutOrStdout(), lines)
		}),
	}
	logsCmd.Flags().IntVarP(&lines, "lines", "n", 40, "show the last `lines` of each log")
	commands = append(commands, logsCmd)

	return commands
}

// target is an instance with its own project's manager.
type target struct {
	m  instance.Manager
	id instance.ID
}
