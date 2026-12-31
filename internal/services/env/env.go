// Package env builds the variables the VM gets from the entries' env.
//
// Tools that read a variable get a service's placeholder from there, which the service's proxy,
// in internal/services/http, replaces with the real token on the way out; the developer's other
// variables come with them. The guest writes them to /etc/environment at boot.
//
// Key responsibilities:
//
//   - Variables: [Add] adds each variable of the entries' env to the VM's variables, with its references to
//     secrets replaced.
//   - References: $secret.<name>.placeholder becomes the secret's placeholder and $secret.<name>
//     its value, which then enters the VM; a missing secret fails with the variable's name.
package env

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"

	"caspian/internal/config"
	"caspian/internal/secrets"
)

// Add adds the entries' variables for the VM, with their references to
// secrets replaced: $secret.<name>.placeholder by the secret's placeholder,
// and $secret.<name> by its value, which then enters the VM; loading the
// configuration warned about that.
func Add(vars []config.EnvVar, store *secrets.Store, env map[string]string) error {
	for _, v := range vars {
		var failed error
		value := secretRef.ReplaceAllStringFunc(v.Value, func(ref string) string {
			name := secrets.ReferencedName(ref)
			if strings.HasSuffix(ref, secrets.PlaceholderSuffix) {
				secret, ok := store.Find(name)
				if !ok {
					failed = fmt.Errorf("secret %s does not exist", name)
				}
				return secret.Placeholder
			}
			secret, err := store.Value(name)
			failed = cmp.Or(failed, err)
			return secret
		})
		if failed != nil {
			return fmt.Errorf("%s: %w", v.Name, failed)
		}
		env[v.Name] = value
	}
	return nil
}

// secretRef finds $secret.<name> and $secret.<name>.placeholder references
// in a value.
var secretRef = regexp.MustCompile(`\$secret\.[A-Za-z0-9_-]+(\.placeholder)?`)
