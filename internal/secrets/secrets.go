// Package secrets is the only package that reads secret values.
//
// Secrets live in secrets folders, in YAML files whose only key is secrets. Caspian reads every
// file to learn which secrets exist, but keeps no value: a value is read again from its file only
// when the configuration refers to it and a service needs it.
//
// Key responsibilities:
//
//   - Store: [Load] learns the secrets of a set of folders with their placeholders, refusing
//     invalid files and a name defined twice, and warning about files other users can read.
//   - References: $secret.<name> and $secret.<name>.placeholder, and the names no file defines.
//   - Values: [Store.Value] reads a value now; [Store.Reader] reads it again for a running
//     service when its file changes. No error ever shows a value.
package secrets

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// namePattern is what a secret's name may contain; it matches the
// $secret.<name> references the configuration schema accepts.
var namePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Reference is the prefix of a reference to a secret in the configuration:
// $secret.<name> is its value, $secret.<name>.placeholder its placeholder.
const Reference = "$secret."

// PlaceholderSuffix ends a reference to a secret's placeholder.
const PlaceholderSuffix = ".placeholder"

// Secret is a secret that exists: its name, the file that defines it, and
// its placeholder, which is not secret.
type Secret struct {
	Name        string
	File        string
	Placeholder string
}

// Store knows which secrets a set of folders defines, without their values.
type Store struct {
	// Secrets are sorted by name.
	Secrets []Secret
	// Warnings are problems that do not stop Caspian, such as a file other
	// users can read.
	Warnings []string
}

// Folder is a secrets folder and whether it must exist: the org's own folder
// may be missing (the org has no secrets yet), a folder a project adds may not.
type Folder struct {
	Path     string
	Required bool
}

// Load reads every *.yaml file of the folders to learn which
// secrets exist.
// It refuses a file that is not a valid secrets file and a name defined twice,
// naming both files.
func Load(folders []Folder) (*Store, error) {
	store := &Store{}
	where := map[string]string{}
	for _, folder := range folders {
		files, err := folderFiles(folder, store)
		if err != nil {
			return nil, err
		}
		for _, path := range files {
			found, err := readSecrets(path, store)
			if err != nil {
				return nil, err
			}
			for _, secret := range found {
				if first, ok := where[secret.Name]; ok {
					return nil, fmt.Errorf("secret %s is defined twice: in %s and in %s", secret.Name, first, path)
				}
				where[secret.Name] = path
				store.Secrets = append(store.Secrets, secret)
			}
		}
	}
	slices.SortFunc(store.Secrets, func(a, b Secret) int { return cmp.Compare(a.Name, b.Name) })
	return store, nil
}

// folderFiles lists a folder's *.yaml files and warns when other users can
// read the folder.
func folderFiles(folder Folder, store *Store) ([]string, error) {
	info, err := os.Stat(folder.Path)
	if errors.Is(err, fs.ErrNotExist) && !folder.Required {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("secrets folder: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("secrets folder %s is not a folder", folder.Path)
	}
	if info.Mode().Perm()&0o077 != 0 {
		store.Warnings = append(store.Warnings, fmt.Sprintf("secrets folder %s can be read by other users; "+
			"chmod 700 it", folder.Path))
	}
	files, err := filepath.Glob(filepath.Join(folder.Path, "*.yaml"))
	if err != nil {
		return nil, err
	}
	slices.Sort(files)
	return files, nil
}

// file is the content of a secrets file: its secrets by name.
type file struct {
	Secret map[string]entry
}

// entry is one secret: its value and its placeholder.
type entry struct {
	Value       string
	Placeholder string
}

// checkEntries checks each secret of a file: its name, its value and its
// placeholder. No message shows a value.
func checkEntries(path string, f *file) error {
	for name, e := range f.Secret {
		if !namePattern.MatchString(name) {
			return fmt.Errorf("%s: secret name %q: use letters, digits, - and _", path, name)
		}
		if e.Value == "" {
			return fmt.Errorf("%s: secret %s has no value", path, name)
		}
		if e.Placeholder != "" {
			if err := CheckPlaceholder(e.Value, e.Placeholder); err != nil {
				return fmt.Errorf("%s: secret %s: %w", path, name, err)
			}
		}
	}
	return nil
}

// readSecrets returns the secrets a file defines, with their placeholders
// (the proposed one when the file names none), and warns when other users
// can read it. The values are dropped.
func readSecrets(path string, store *Store) ([]Secret, error) {
	f, err := parse(path)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 {
		store.Warnings = append(store.Warnings, fmt.Sprintf("%s can be read by other users; chmod 600 it", path))
	}
	secrets := make([]Secret, 0, len(f.Secret))
	for name, e := range f.Secret {
		secrets = append(secrets, Secret{Name: name, File: path,
			Placeholder: cmp.Or(e.Placeholder, ProposePlaceholder(name, e.Value))})
	}
	slices.SortFunc(secrets, func(a, b Secret) int { return cmp.Compare(a.Name, b.Name) })
	return secrets, nil
}

// SamePlaceholder returns two secrets of the store with the same
// placeholder, which the proxy could not tell apart, if there are any.
func (s *Store) SamePlaceholder() (Secret, Secret, bool) {
	seen := map[string]Secret{}
	for _, secret := range s.Secrets {
		if other, ok := seen[secret.Placeholder]; ok {
			return other, secret, true
		}
		seen[secret.Placeholder] = secret
	}
	return Secret{}, Secret{}, false
}

// Find returns the secret with this name.
func (s *Store) Find(name string) (Secret, bool) {
	byName := func(sec Secret, n string) int { return cmp.Compare(sec.Name, n) }
	i, found := slices.BinarySearchFunc(s.Secrets, name, byName)
	if !found {
		return Secret{}, false
	}
	return s.Secrets[i], true
}

// Missing returns the names among refs (written as $secret.<name> or
// $secret.<name>.placeholder) that no file defines.
func (s *Store) Missing(refs []string) []string {
	var missing []string
	for _, ref := range refs {
		name := ReferencedName(ref)
		if _, ok := s.Find(name); !ok && !slices.Contains(missing, name) {
			missing = append(missing, name)
		}
	}
	return missing
}

// ReferencedName returns the name of the secret a reference names.
func ReferencedName(ref string) string {
	return strings.TrimSuffix(strings.TrimPrefix(ref, Reference), PlaceholderSuffix)
}

// Value reads a secret's value from its file, now. Callers keep it in memory
// only and never print or log it.
func (s *Store) Value(name string) (string, error) {
	secret, ok := s.Find(name)
	if !ok {
		return "", fmt.Errorf("secret %s does not exist", name)
	}
	f, err := parse(secret.File)
	if err != nil {
		return "", err
	}
	e, ok := f.Secret[name]
	if !ok {
		return "", fmt.Errorf("secret %s is no longer in %s", name, secret.File)
	}
	return e.Value, nil
}

// Reader returns a function that reads a secret's value for a running
// service: from its file when the file changed since the last read, from
// memory otherwise. A secret replaced with `caspian secret set`, or edited by
// hand, takes effect at the next request, without a restart.
func (s *Store) Reader(name string) (func() (string, error), error) {
	secret, ok := s.Find(name)
	if !ok {
		return nil, fmt.Errorf("secret %s does not exist", name)
	}
	var lock sync.Mutex
	var value string
	var read time.Time
	return func() (string, error) {
		lock.Lock()
		defer lock.Unlock()
		info, err := os.Stat(secret.File)
		if err != nil {
			return "", err
		}
		if value != "" && info.ModTime().Equal(read) {
			return value, nil
		}
		fresh, err := s.Value(name)
		if err != nil {
			return "", err
		}
		value, read = fresh, info.ModTime()
		return value, nil
	}, nil
}
