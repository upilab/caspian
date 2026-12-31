// Package schema holds the JSON Schema of Caspian's configuration files.
//
// The schema is built into the binary: Caspian checks every configuration file it reads against
// it, and `caspian config check` reports what does not match. The same file serves editors, which
// complete and check the keys of a file that names it.
//
// Key responsibilities:
//
//   - Schema: [Caspian], one schema for every kind of file. It accepts the keys of every kind, and
//     Caspian refuses in a file the keys of another kind.
package schema

import _ "embed"

// Caspian is the schema of every configuration file: defaults.yaml, org.yaml, caspian.yaml, the
// files beside it and the files they include, the files of the secrets and modules folders, and
// ~/.caspian/host.yaml.
//
//go:embed caspian.schema.json
var Caspian []byte
