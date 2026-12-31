// The developer's own files and folders that Caspian changes: the binary on PATH, the shells'
// startup files and completion, and the SSH configuration.
//
// `caspian setup` and `self-update` write them, and `setup --remove` takes out what they added.
//
// Key responsibilities:
//
//   - Program: ~/.local/bin, and the caspian binary that setup installs there.
//   - Shells: the startup files of bash and zsh, and the completion files of bash, zsh and fish,
//     under $XDG_DATA_HOME and $XDG_CONFIG_HOME or their defaults.
//   - SSH: the developer's ~/.ssh/config.

package state

import "path/filepath"

// LocalBin is ~/.local/bin, the folder on PATH where setup installs caspian.
func (h Home) LocalBin() string { return filepath.Join(h.User, ".local", "bin") }

// InstalledBinary is where setup installs the caspian binary: ~/.local/bin/caspian.
func (h Home) InstalledBinary() string { return filepath.Join(h.LocalBin(), "caspian") }

// Bashrc is bash's startup file, ~/.bashrc.
func (h Home) Bashrc() string { return filepath.Join(h.User, ".bashrc") }

// Zshrc is zsh's startup file, ~/.zshrc.
func (h Home) Zshrc() string { return filepath.Join(h.User, ".zshrc") }

// UserSSHConfig is the developer's own SSH configuration, ~/.ssh/config.
func (h Home) UserSSHConfig() string { return filepath.Join(h.User, ".ssh", "config") }

// CompletionFiles are where the shells load completion from by themselves, by shell: bash (with
// bash-completion), zsh (once the folder is on fpath) and fish, under $XDG_DATA_HOME and
// $XDG_CONFIG_HOME or their defaults.
func (h Home) CompletionFiles() map[string]string {
	return completionFiles(xdgDir("XDG_DATA_HOME", h.dataHome()), xdgDir("XDG_CONFIG_HOME", h.configHome()))
}

// DefaultCompletionFiles are the completion files under the XDG defaults, whatever the variables
// say now: an earlier setup may have written them there.
func (h Home) DefaultCompletionFiles() map[string]string {
	return completionFiles(h.dataHome(), h.configHome())
}

// dataHome is the default of $XDG_DATA_HOME, ~/.local/share.
func (h Home) dataHome() string { return filepath.Join(h.User, ".local", "share") }

// configHome is the default of $XDG_CONFIG_HOME, ~/.config.
func (h Home) configHome() string { return filepath.Join(h.User, ".config") }

// completionFiles are the completion files under a data and a config folder.
func completionFiles(data, config string) map[string]string {
	return map[string]string{
		"bash": filepath.Join(data, "bash-completion", "completions", "caspian"),
		"zsh":  filepath.Join(data, "zsh", "site-functions", "_caspian"),
		"fish": filepath.Join(config, "fish", "completions", "caspian.fish"),
	}
}
