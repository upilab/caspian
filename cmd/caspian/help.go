// What `caspian --help` hides, and shows with -v.
//
// The help itself is internal/cli's, which caspian-guest shares.
//
// Key responsibilities:
//
//   - Hidden: with -v, the commands used behind the scenes and the hidden flags (showHidden).

package main

import (
	"slices"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"caspian/internal/instance"
)

// behindTheScenes are the commands that ssh and Caspian run, or install by
// themselves, which help hides; `caspian -v --help` lists them in a group
// of their own, last.
var behindTheScenes = struct {
	title    string
	commands []string
}{"Used behind the scenes:", []string{"ssh-proxy", "ssh-known-hosts", instance.HostCommand, "completion"}}

// behindTheScenesID is the group of behindTheScenes.
const behindTheScenesID = "behind-the-scenes"

// showHidden makes help show what it hides, for `-v --help`: the commands of
// behindTheScenes, in their group, and the command's hidden flags, such as
// the ones Caspian passes itself. Help ends the command, so nothing is
// hidden again.
func showHidden(root, cmd *cobra.Command) {
	if cmd == root {
		root.AddGroup(&cobra.Group{ID: behindTheScenesID, Title: behindTheScenes.title})
		for _, c := range root.Commands() {
			if slices.Contains(behindTheScenes.commands, c.Name()) {
				c.Hidden, c.GroupID = false, behindTheScenesID
			}
		}
	}
	cmd.Flags().VisitAll(func(f *pflag.Flag) { f.Hidden = false })
}
