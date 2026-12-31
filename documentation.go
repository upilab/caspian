// Package caspian holds the user documentation and the licenses, which Caspian's release carries.
//
// The pages are Markdown, and nothing builds them: users read them in the repository, on the host
// in ~/.caspian, and in the VM in /opt/caspian/share, always those of their version. The package
// is at the top of the repository because README.md is the first page, and a Go package can embed
// only the files below it.
//
// Key responsibilities:
//
//   - Files: [Documentation], the pages and their pictures. The initramfs takes the pages from it
//     (components/initramfs/mkinitramfs).
//   - Install: [WriteDocumentation] puts them in a folder of the host.
package caspian

import (
	"embed"
	"os"
	"path/filepath"
)

// Documentation has the pages, the pictures, Caspian's license and those of the work of others in its
// programs (scripts/licenses.py), by their path in the repository. A new folder of pages must be named
// here, which a test checks (test/documentation_test.go).
//
//go:embed README.md CONTRIBUTING.md go.mod LICENSE NOTICE licenses
//go:embed doc/*.md doc/configuration doc/images doc/understand
var Documentation embed.FS

// Pictures is the folder of [Documentation] with the pictures.
const Pictures = "doc/images"

// WriteDocumentation writes [Documentation] into folder, in place of the files that are there: a
// page that this version no longer has must not stay.
func WriteDocumentation(folder string) error {
	for _, old := range []string{"README.md", "CONTRIBUTING.md", "go.mod", "LICENSE", "NOTICE", "licenses", "doc"} {
		if err := os.RemoveAll(filepath.Join(folder, old)); err != nil {
			return err
		}
	}
	return os.CopyFS(folder, Documentation)
}
