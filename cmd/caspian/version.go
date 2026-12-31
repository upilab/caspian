// What `caspian --version` prints after its first line.
//
// The first line, "caspian <version>", is for scripts; the rest is for bug reports: the versions of
// the components this binary uses (the initramfs always has Caspian's own), the distribution's
// virtiofsd, and the Go that the binary was built with.
//
// Key responsibilities:
//
//   - Components: the version of each component in the manifest except the initramfs, or why
//     there are none.
//   - virtiofsd: on Linux, its version and path, or that it is not installed.
//   - Build: the Go version. For a plain `go build`, whose version is always dev, also the commit's
//     first seven characters, marked when the tree had uncommitted changes.

package main

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"

	"caspian/internal/doctor"
	"caspian/internal/selfupdate"
)

// versionDetails returns the lines after the first of `caspian --version`.
func versionDetails() string {
	var b strings.Builder
	row := func(name, value string) { _, _ = fmt.Fprintf(&b, "  %-17s %s\n", name, value) }
	manifest, err := selfupdate.Current()
	switch {
	case err != nil:
		row("components", "the manifest does not read: "+err.Error())
	case manifest.Development():
		row("components", "none: a development build has no component manifest")
	default:
		for _, c := range manifest.Components {
			if c.Name != "initramfs" {
				row(c.Name, c.Version)
			}
		}
	}
	if runtime.GOOS == "linux" {
		switch version, path := doctor.VirtiofsdVersion(); {
		case path == "":
			row("virtiofsd", "not installed")
		case version == "":
			row("virtiofsd", "from the distribution, "+path)
		default:
			row("virtiofsd", version+"   from the distribution, "+path)
		}
	}
	built := runtime.Version()
	if info, ok := debug.ReadBuildInfo(); ok {
		var revision, modified string
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				revision = s.Value
			case "vcs.modified":
				modified = s.Value
			}
		}
		if len(revision) >= 7 {
			built += ", commit " + revision[:7]
			if modified == "true" {
				built += " with uncommitted changes"
			}
		}
	}
	row("built with", built)
	return b.String()
}
