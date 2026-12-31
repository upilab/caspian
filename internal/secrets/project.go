// The secrets of one project.
//
// [ForProject] loads the org's own secrets folder and the folders the configuration adds, and
// refuses a configuration that refers to a secret no folder defines; [Used] reports whether the
// configuration refers to a secret.
//
// Key responsibilities:
//
//   - Loading: [ForProject] loads the org's secrets folder first, which may not exist yet, then
//     the folders the configuration adds, which must exist.
//   - Checks: it refuses a configuration that uses a secret no folder defines, and two secrets with
//     the same placeholder, because Caspian tells services apart by their placeholders.
//   - References: [Used] reports whether the configuration refers to a secret.

package secrets

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"caspian/internal/config"
	"caspian/internal/ui"
)

// ForProject loads the secrets folders of a merged configuration, the org's
// own first. It refuses a configuration that refers to a secret no folder
// defines, naming it, because a secret that is used must exist.
func ForProject(c config.Config) (*Store, error) {
	store, err := ProjectFolders(c)
	if err != nil {
		return nil, err
	}
	if missing := store.Missing(c.SecretReferences()); len(missing) > 0 {
		return nil, MissingError(c.Org, missing)
	}
	// The proxy tells services apart by their placeholders.
	if a, b, same := store.SamePlaceholder(); same {
		return nil, fmt.Errorf("secrets %s (%s) and %s (%s) have the same placeholder, %s; give one of them "+
			"its own with `caspian secret set`", a.Name, a.File, b.Name, b.File, a.Placeholder)
	}
	return store, nil
}

// ProjectFolders loads the secrets folders of a merged configuration, the org's own first, and
// checks nothing else.
func ProjectFolders(c config.Config) (*Store, error) {
	folders := make([]Folder, 0, len(c.SecretFolders))
	for i, path := range c.SecretFolders {
		// The org's folder (first) may not exist yet; a folder the project
		// adds must.
		folders = append(folders, Folder{Path: path, Required: i > 0})
	}
	return Load(folders)
}

// MissingError is the error for secrets that the configuration uses and that are not stored, with
// the command that stores each in the org's own folder.
func MissingError(org string, missing []string) error {
	what := "a secret that is not stored yet: "
	help := "store it with:"
	if len(missing) > 1 {
		what, help = "secrets that are not stored yet: ", "store them with:"
	}
	for _, name := range missing {
		help += "\n`caspian secret set " + org + " " + name + "`"
	}
	return ui.WithHelp(errors.New("the configuration uses "+what+strings.Join(missing, ", ")), help)
}

// Used reports whether the configuration refers to a secret.
func Used(c config.Config, name string) bool {
	for _, ref := range c.SecretReferences() {
		if ReferencedName(ref) == name {
			return true
		}
	}
	return false
}

// Names returns the names of the secrets that a configuration's folders define, sorted, for the
// project's schema; a folder that does not load adds none. No value is read.
func Names(c config.Config) []string {
	var names []string
	for _, path := range c.SecretFolders {
		store, err := Load([]Folder{{Path: path}})
		if err != nil {
			continue
		}
		for _, s := range store.Secrets {
			names = append(names, s.Name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
