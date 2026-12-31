// An instance's SSH names.
//
// An SSH name is any of the instance's names (see find.go) followed by .caspian, such as
// organization1.project1.main.caspian or project1.main.caspian, as long as it means one instance.
//
// Key responsibilities:
//
//   - Names: the full SSH name, and the shorter one shown while no other org has the same project
//     and instance.
//   - Lookup: the instance an SSH name means, for `caspian ssh-proxy`, and the host key its guest
//     reported, for `caspian ssh-known-hosts`.

package instance

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"caspian/internal/ssh"
	"caspian/internal/state"
)

// FullSSHName returns the instance's full SSH name, org.project.name.caspian,
// which always means it.
func (id ID) FullSSHName() string { return id.String() + ssh.Domain }

// SSHName returns the name to show for an instance: project.name.caspian
// while no other org has the same project and instance, else the full one.
func SSHName(paths state.Paths, id ID) string {
	short := id.Project + "." + id.Name
	if found, err := Find(paths, short); err == nil && len(found) == 1 {
		return short + ssh.Domain
	}
	return id.FullSSHName()
}

// FindBySSHName returns the instance an SSH name means; a name that matches
// several instances is refused, with their full SSH names.
func FindBySSHName(paths state.Paths, host string) (ID, error) {
	name, ok := strings.CutSuffix(strings.ToLower(host), ssh.Domain)
	if !ok || name == "" {
		return ID{}, fmt.Errorf("%q is not the SSH name of an instance: want <org>.<project>.<instance>%s, "+
			"or a shorter name that means one instance", host, ssh.Domain)
	}
	found, err := Find(paths, name)
	if err != nil {
		return ID{}, err
	}
	switch len(found) {
	case 0:
		return ID{}, fmt.Errorf("there is no instance %s (%s)", name, host)
	case 1:
		return found[0], nil
	}
	var full []string
	for _, id := range found {
		full = append(full, id.FullSSHName())
	}
	return ID{}, fmt.Errorf("%s means several instances; use one of: %s", host, strings.Join(full, ", "))
}

// HostKey returns the SSH host key an instance's guest reported, for
// `caspian ssh-known-hosts`.
func HostKey(paths state.Paths, id ID) (string, error) {
	key, err := os.ReadFile(filepath.Join(DirsOf(paths, id).State, hostKeyFile))
	if err != nil {
		return "", fmt.Errorf("the SSH host key of %s: %w", id, err)
	}
	if !ssh.ValidHostKey(string(key)) {
		return "", fmt.Errorf("the SSH host key of %s is not one SSH key on one line", id)
	}
	return strings.TrimSpace(string(key)), nil
}
