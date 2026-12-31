// `caspian doctor` and `caspian self-update`.
//
// doctor checks that the machine can run Caspian, and self-update installs the latest release,
// components first, then runs the new binary's `caspian cleanup`.
//
// Key responsibilities:
//
//   - doctor: runs the checks and prints them; the command fails when a check fails.
//   - self-update: installs the latest release, never an older one than the running version; for
//     a binary that a package manager installed, it only names the new version.
//   - Cleanup: after a replacement, runs the new binary's `caspian cleanup`; a failure is only a
//     warning. `caspian setup` does so too when it replaces a binary.
//   - Completion: installs shell completion or refreshes it, also when Caspian is up to date.

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"

	"caspian/internal/cli"
	"caspian/internal/config"
	"caspian/internal/doctor"
	"caspian/internal/selfupdate"
	"caspian/internal/ui"
)

// newDoctorCommands builds `caspian doctor`.
func newDoctorCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	doctorCmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check KVM, the components and their checksums, virtiofsd, the host kernel and the SSH Include line",
		Args:  cli.MaxArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := g.home()
			if err != nil {
				return err
			}
			manifest, err := selfupdate.Current()
			if err != nil {
				return err
			}
			limit, err := config.HostMemoryLimit(home)
			if err != nil {
				return err
			}
			if !doctor.Print(cmd.OutOrStdout(), doctor.Run(home, manifest, limit)) {
				return errors.New("some checks failed")
			}
			return nil
		},
	}
	commands = append(commands, doctorCmd)

	return commands
}

// newSelfUpdateCommands builds `caspian self-update`.
func newSelfUpdateCommands(g *globals) []*cobra.Command {
	var commands []*cobra.Command

	selfUpdateCmd := &cobra.Command{
		Use:   "self-update",
		Short: "Download and verify the latest release and the components it needs",
		Args:  cli.MaxArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := g.home()
			if err != nil {
				return err
			}
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			if resolved, err := filepath.EvalSymlinks(exe); err == nil {
				exe = resolved
			}
			out := cmd.OutOrStdout()
			result, err := selfupdate.Update(cmd.Context(), home, selfupdate.DefaultSource(), version, exe, out)
			switch {
			case err != nil:
				return err
			case result.Replaced:
				ui.New(out).Step("Updated", "caspian", result.From+" → "+result.To)
			case result.Older:
				ui.New(out).Step("Up to date", "caspian "+result.From, "newer than the latest release, "+result.To)
			case result.From == result.To:
				ui.New(out).Step("Up to date", "caspian "+result.From, "the latest release")
			default:
				ui.New(out).Line(fmt.Sprintf("caspian %s is available; update it with the package manager that "+
					"installed %s", result.To, exe))
				return nil
			}
			if result.Replaced {
				cleanUpAfterUpdate(cmd, exe)
			}
			// Shell completion comes with Caspian too: installed when missing
			// and refreshed otherwise. The scripts ask the binary for the
			// names at each Tab, so the one this binary writes stays right.
			_, err = os.Stat(home.CompletionFiles()["bash"])
			missing := os.IsNotExist(err)
			if err := installCompletion(cmd.Root(), home); err != nil {
				return err
			}
			if missing {
				ui.New(out).Step("Installed", "shell completion", "bash, zsh and fish; open a new terminal")
			}
			return nil
		},
	}
	commands = append(commands, selfUpdateCmd)

	return commands
}

// cleanUpAfterUpdate runs the new binary's `caspian cleanup`, so its manifest
// and its rules say what is no longer needed; it prints only what it
// removed. A failure is a warning: the update itself is done.
func cleanUpAfterUpdate(cmd *cobra.Command, exe string) {
	cleanup := exec.CommandContext(cmd.Context(), exe, "cleanup", "--"+afterUpdateFlag)
	cleanup.Stdout, cleanup.Stderr = cmd.OutOrStdout(), cmd.ErrOrStderr()
	if err := cleanup.Run(); err != nil {
		ui.New(cmd.ErrOrStderr()).Warn("the cleanup after the update failed: "+err.Error(), "run `caspian cleanup`")
	}
}
