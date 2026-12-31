// Caspian's SSH configuration and the line that includes it in the user's.
//
// Caspian keeps its own file, ~/.caspian/ssh/config, which every `caspian start` rewrites, and
// needs one line in the user's ~/.ssh/config to include it.
//
// Key responsibilities:
//
//   - Configuration: [WriteConfig] writes the *.caspian hosts, which ssh reaches and learns the
//     host keys of through the caspian binary, from the template templates/config.
//   - Include line: [HasInclude], [AddInclude] and [RemoveInclude] check, add and remove it at the
//     top of ~/.ssh/config, keeping a dotfile manager's link a link; a refusal is recorded so it
//     is offered only once.

package ssh

import (
	"bufio"
	"bytes"
	_ "embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"caspian/internal/state"
)

// IncludeLine is the line Caspian adds once, with the user's consent, at the
// top of ~/.ssh/config.
const IncludeLine = "Include ~/.caspian/ssh/config"

// ConfigFile is Caspian's SSH configuration.
func ConfigFile(home state.Home) string { return filepath.Join(home.SSH(), "config") }

// userConfigTarget is the file to change for the user's own SSH
// configuration: ~/.ssh/config, or the file it links to, so a dotfile
// manager's link (stow, home-manager, chezmoi) stays a link.
func userConfigTarget(home state.Home) string {
	path := home.UserSSHConfig()
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// declinedFile records that the user declined the Include line, so it is
// offered only once.
func declinedFile(home state.Home) string { return filepath.Join(home.SSH(), "include-declined") }

// WriteConfig writes Caspian's SSH configuration. caspian is the absolute path
// of the caspian binary, which ssh runs to reach an instance (ProxyCommand)
// and to learn its host key (KnownHostsCommand, OpenSSH 8.5 and later): a
// short name may come to mean another instance, so no host key is written
// under a name. The other paths are written in full too, so the file does
// not depend on how ssh expands ~.
func WriteConfig(home state.Home, caspian string) error {
	if err := os.MkdirAll(home.SSH(), 0o700); err != nil {
		return err
	}
	var content bytes.Buffer
	err := configTemplate.Execute(&content, struct{ Include, Caspian, Key string }{
		Include: IncludeLine, Caspian: quote(caspian), Key: quote(home.SSHKey())})
	if err != nil {
		return err
	}
	return writeIfChanged(ConfigFile(home), content.Bytes(), 0o600)
}

// configTemplateText is the template of Caspian's SSH configuration,
// templates/config.
//
//go:embed templates/config
var configTemplateText string

// configTemplate is configTemplateText, parsed once; WriteConfig fills it in.
var configTemplate = template.Must(template.New("config").Parse(configTemplateText))

// quote quotes a path for ssh_config when it holds a space.
func quote(path string) string {
	if strings.ContainsAny(path, " \t") {
		return `"` + path + `"`
	}
	return path
}

// writeIfChanged writes a file with [state.WriteFile], only when its content
// differs.
func writeIfChanged(path string, content []byte, mode os.FileMode) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, content) {
		return nil
	}
	return state.WriteFile(path, content, mode)
}

// HasInclude reports whether ~/.ssh/config includes Caspian's configuration
// before any Host or Match block, where it applies to every host.
func HasInclude(home state.Home) bool {
	data, err := os.ReadFile(home.UserSSHConfig())
	if err != nil {
		return false
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		keyword := strings.ToLower(fields[0])
		if keyword == "include" && len(fields) == 2 && home.Expand(fields[1]) == ConfigFile(home) {
			return true
		}
		if keyword == "host" || keyword == "match" {
			return false
		}
	}
	return false
}

// IncludeDeclined reports whether the user declined the Include line before.
func IncludeDeclined(home state.Home) bool {
	_, err := os.Stat(declinedFile(home))
	return err == nil
}

// DeclineInclude records that the user declined the Include line.
func DeclineInclude(home state.Home) error {
	if err := os.MkdirAll(home.SSH(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(declinedFile(home), []byte("The user declined to add "+IncludeLine+
		" to ~/.ssh/config; `caspian doctor` reports it. Delete this file to be asked again.\n"), 0o600)
}

// includeComment is the line AddInclude writes above the Include line.
const includeComment = "# Added by Caspian: SSH names of its instances (*.caspian)"

// RemoveInclude takes the Include line that AddInclude wrote, with its
// comment, out of ~/.ssh/config, keeping the rest, an Include the user wrote
// included; it reports whether it changed the file.
func RemoveInclude(home state.Home) (bool, error) {
	path := userConfigTarget(home)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	lines := strings.SplitAfter(string(data), "\n")
	var kept []string
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == includeComment && i+1 < len(lines) &&
			strings.TrimSpace(lines[i+1]) == IncludeLine {
			i++
			// The blank line AddInclude wrote after it goes too.
			if i+1 < len(lines) && lines[i+1] == "\n" {
				i++
			}
			continue
		}
		kept = append(kept, lines[i])
	}
	if len(kept) == len(lines) {
		return false, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	return true, writeIfChanged(path, []byte(strings.Join(kept, "")), info.Mode().Perm())
}

// AddInclude puts the Include line at the top of ~/.ssh/config, creating the
// file if needed and keeping the rest as it is.
func AddInclude(home state.Home) error {
	path := userConfigTarget(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	old, err := os.ReadFile(path)
	mode := os.FileMode(0o600)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	default:
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
	}
	content := []byte(includeComment + "\n" + IncludeLine + "\n\n")
	return writeIfChanged(path, append(content, old...), mode)
}
