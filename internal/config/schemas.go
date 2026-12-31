// The schema of the configuration's files where editors find it.
//
// Each file that Caspian writes names its schema on its first line, by a path relative to the
// file, since editors do not expand ~: the files under ~/.caspian name the schema that Caspian
// writes to ~/.caspian/schema/, and a project's files name the project's own schema, which
// projectschema.go writes.
//
// Key responsibilities:
//
//   - Fixed schema: [WriteSchemas] writes the schema built into the binary, when `caspian setup`,
//     the binary after `caspian self-update` and `caspian org add` run, so it follows the release.

package config

import (
	"bytes"
	"os"
	"path/filepath"

	"caspian/internal/state"
	"caspian/schema"
)

// SchemaFile is the schema's file in ~/.caspian/schema/, which the files under ~/.caspian name.
const SchemaFile = "caspian.schema.json"

// WriteSchemas writes the schema built into the binary to ~/.caspian/schema/, only when it
// differs.
func WriteSchemas(home state.Home) error {
	if err := os.MkdirAll(home.Schemas(), 0o755); err != nil {
		return err
	}
	path := filepath.Join(home.Schemas(), SchemaFile)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, schema.Caspian) {
		return nil
	}
	return state.WriteFile(path, schema.Caspian, 0o644)
}
