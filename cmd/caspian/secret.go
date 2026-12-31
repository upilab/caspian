// The `caspian secret` commands: ls, set and rm.
//
// Values are read from the terminal without echo, or from standard input, and never printed;
// placeholders, which are not secret, are proposed, shown and listed.
//
// Key responsibilities:
//
//   - ls: an org's secrets, or the project's with whether any of its instances uses each.
//   - set: reads the value, refusing one pasted over several lines, then proposes the
//     placeholder, which Enter accepts.
//   - rm: removes a secret that `caspian secret set` wrote.

package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"caspian/internal/cli"
	"caspian/internal/config"
	"caspian/internal/secrets"
	"caspian/internal/ui"
)

// newSecretCommands builds `caspian secret` and its subcommands.
func newSecretCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	secretCmd := &cobra.Command{Use: "secret", Short: "List, set and remove secrets; never shows values"}

	lsCmd := &cobra.Command{
		Use:   "ls [org]",
		Short: "List secret names, the file each comes from and whether the project uses it",
		Args:  cli.MaxArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				return listOrgSecrets(cmd.OutOrStdout(), cmd.ErrOrStderr(), g, args[0])
			}
			return listProjectSecrets(cmd.OutOrStdout(), cmd.ErrOrStderr(), g)
		},
	}
	secretCmd.AddCommand(lsCmd)

	secretCmd.AddCommand(newSecretSetCommands(g)...)

	rmCmd := &cobra.Command{
		Use:   "rm <org> <name>",
		Short: "Remove a secret that `caspian secret set` wrote",
		Args:  cli.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := g.home()
			if err != nil {
				return err
			}
			return secrets.Remove(home.OrgSecrets(args[0]), args[1])
		},
	}
	secretCmd.AddCommand(rmCmd)

	commands = append(commands, secretCmd)

	return commands
}

// newSecretSetCommands builds `caspian secret set`: it reads the value, then
// proposes a placeholder, which the developer accepts or replaces.
func newSecretSetCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	var placeholder string
	setCmd := &cobra.Command{
		Use:   "set <org> <name>",
		Short: "Prompt for a value and a placeholder and write secrets/<name>.yaml (mode 0600)",
		Args:  cli.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := g.home()
			if err != nil {
				return err
			}
			org, name := args[0], args[1]
			if err := config.EnsureOrg(home, org); err != nil {
				if _, statErr := os.Stat(home.Org(org)); statErr != nil {
					return config.UnknownOrg(home, org)
				}
				return err
			}
			folder := home.OrgSecrets(org)
			value, err := readValue(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), name)
			if err != nil {
				return err
			}
			// A secret set again keeps its placeholder, which running VMs know.
			proposal := secrets.ProposePlaceholder(name, value)
			if store, err := secrets.Load([]secrets.Folder{{Path: folder}}); err == nil {
				if secret, ok := store.Find(name); ok {
					proposal = secret.Placeholder
				}
			}
			if placeholder == "" {
				if placeholder, err = readPlaceholder(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), proposal); err != nil {
					return err
				}
			}
			if err := secrets.Set(folder, name, value, placeholder); err != nil {
				return err
			}
			ui.New(cmd.OutOrStdout()).Step("Written", "secret "+name, "in "+home.Short(folder)+
				", placeholder "+placeholder)
			return nil
		},
	}
	setCmd.Flags().StringVar(&placeholder, "placeholder", "", "the `placeholder` the VM sees, instead of the proposed one")
	commands = append(commands, setCmd)

	return commands
}

// listProjectSecrets lists the secrets of the project in the current folder,
// with whether the configuration of any of its instances uses each, and those
// that an instance uses and no folder holds, with the commands that store
// them.
func listProjectSecrets(out, errOut io.Writer, g *globals) error {
	all, err := loadInstances(g)
	if err != nil {
		return err
	}
	merged := all[0]
	store, err := secrets.ProjectFolders(merged.Config)
	if err != nil {
		return err
	}
	var missing []string
	for _, instance := range all {
		for _, name := range store.Missing(instance.Config.SecretReferences()) {
			if !slices.Contains(missing, name) {
				missing = append(missing, name)
			}
		}
	}
	home, err := g.home()
	if err != nil {
		return err
	}
	table := ui.Table{Header: []string{"NAME", "USED", "PLACEHOLDER", "FILE"}}
	for _, s := range store.Secrets {
		used := "no"
		for _, instance := range all {
			if secrets.Used(instance.Config, s.Name) {
				used = "yes"
				break
			}
		}
		table.Add(ui.Cell{Text: s.Name}, ui.Cell{Text: used}, ui.Cell{Text: s.Placeholder},
			ui.Cell{Text: home.Short(s.File)})
	}
	for _, name := range missing {
		table.Add(ui.Cell{Text: name}, ui.Cell{Text: "yes"}, ui.Cell{Text: ""}, ui.Cell{Text: "not stored yet"})
	}
	ui.New(out).Write(table)
	warn(errOut, merged.Warnings)
	warn(errOut, store.Warnings)
	if len(missing) > 0 {
		warnError(errOut, secrets.MissingError(merged.Config.Org, missing))
	}
	return nil
}

// listOrgSecrets lists the secrets of an org's own folder.
func listOrgSecrets(out, errOut io.Writer, g *globals, org string) error {
	home, err := g.home()
	if err != nil {
		return err
	}
	if _, err := os.Stat(home.Org(org)); err != nil {
		return config.UnknownOrg(home, org)
	}
	store, err := secrets.Load([]secrets.Folder{{Path: home.OrgSecrets(org)}})
	if err != nil {
		return err
	}
	warn(errOut, store.Warnings)
	table := ui.Table{Header: []string{"NAME", "PLACEHOLDER", "FILE"}}
	for _, s := range store.Secrets {
		table.Add(ui.Cell{Text: s.Name}, ui.Cell{Text: s.Placeholder}, ui.Cell{Text: home.Short(s.File)})
	}
	ui.New(out).Write(table)
	return nil
}

// readValue reads a secret's value: from the terminal without echo, or the
// first line of standard input when it is not a terminal (for scripts). A
// value pasted on the terminal with more lines is refused, and the rest
// discarded, so no part of it reaches the next prompt or the shell.
func readValue(ctx context.Context, in io.Reader, prompt io.Writer, name string) (string, error) {
	if f, ok := terminalFile(in); ok {
		_, _ = fmt.Fprintf(prompt, "Value of %s (not shown): ", name)
		value, err := readHidden(ctx, int(f.Fd()))
		_, _ = fmt.Fprintln(prompt)
		if err != nil {
			return "", err
		}
		if discardPending(int(f.Fd())) {
			return "", ui.WithHelp(errors.New("the value came with more lines, so it was cut at the first one; "+
				"nothing was written"), "copy the value again as one line: widen the terminal it is shown in, "+
				"or join its lines in an editor")
		}
		return strings.TrimSpace(value), nil
	}
	line, err := readLine(ctx, in)
	return strings.TrimSpace(line), err
}

// readPlaceholder asks for the placeholder on the terminal, showing the
// proposal that Enter accepts; without a terminal, the proposal is taken.
func readPlaceholder(ctx context.Context, in io.Reader, prompt io.Writer, proposal string) (string, error) {
	f, ok := terminalFile(in)
	if !ok {
		return proposal, nil
	}
	_, _ = fmt.Fprintf(prompt, "Placeholder the VM sees [%s]: ", proposal)
	line, err := readLine(ctx, f)
	if err != nil {
		return "", err
	}
	return cmp.Or(strings.TrimSpace(line), proposal), nil
}
