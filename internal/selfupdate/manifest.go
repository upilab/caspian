// Package selfupdate keeps Caspian and its components current.
//
// The binary carries a manifest of the component versions it needs with their checksums;
// components are stored in ~/.caspian/components/<name>/<version>/, downloaded on first use or
// by `caspian self-update`, and always verified against a checksum before use.
//
// Key responsibilities:
//
//   - Manifest: [Current] reads the manifest built into the binary; a development build has none.
//   - Names: [ParseManifest] checks that every name is safe to use as a path in the store.
package selfupdate

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
)

// Component is one file Caspian needs besides itself: the kernel, the
// initramfs, Cloud Hypervisor or the builder disk.
type Component struct {
	// Name is "kernel", "initramfs", "cloud-hypervisor" or "builder".
	Name string `json:"name"`
	// Version is the component's own version; the initramfs always has the
	// binary's.
	Version string `json:"version"`
	// File is the file's name in the store, such as "vmlinux".
	File string `json:"file"`
	// Download is the name of the release file when it differs from File:
	// a gzip-compressed copy, File + ".gz".
	Download string `json:"download,omitempty"`
	// SHA256 is the checksum of File, after decompression.
	SHA256 string `json:"sha256"`
}

// Manifest lists the components one Caspian version needs.
type Manifest struct {
	// Version is the Caspian version the manifest belongs to.
	Version string `json:"version"`
	// Components are the files that version needs.
	Components []Component `json:"components"`
}

// manifestBase64 is the build's manifest as base64-encoded JSON, set by
// scripts/build.py and scripts/release.py with -ldflags
// "-X .../selfupdate.manifestBase64=...". A development build has none.
var manifestBase64 string

// safeName is what component names, versions and file names may contain, so
// that none can point outside the store.
var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

// Current returns the manifest built into this binary. A development build
// returns an empty manifest, which Development reports.
func Current() (Manifest, error) {
	if manifestBase64 == "" {
		return Manifest{}, nil
	}
	data, err := base64.StdEncoding.DecodeString(manifestBase64)
	if err != nil {
		return Manifest{}, fmt.Errorf("the built-in manifest: %w", err)
	}
	return ParseManifest(data)
}

// Development reports whether a manifest is a development build's, which
// names no components.
func (m Manifest) Development() bool {
	return len(m.Components) == 0
}

// Find returns the component with this name.
func (m Manifest) Find(name string) (Component, bool) {
	for _, c := range m.Components {
		if c.Name == name {
			return c, true
		}
	}
	return Component{}, false
}

// Versions returns the versions of the named components that the manifest
// lists, by name, such as the ones a VM starts with.
func (m Manifest) Versions(names ...string) map[string]string {
	versions := map[string]string{}
	for _, name := range names {
		if c, ok := m.Find(name); ok {
			versions[name] = c.Version
		}
	}
	return versions
}

// ParseManifest reads a manifest and checks that every name in it is safe to
// use as a path in the store.
func ParseManifest(data []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("manifest: %w", err)
	}
	for _, c := range m.Components {
		for _, part := range []string{c.Name, c.Version, c.File} {
			if !safeName.MatchString(part) {
				return Manifest{}, fmt.Errorf("manifest: component %q: unsafe name %q", c.Name, part)
			}
		}
		if c.Download != "" && c.Download != c.File && c.Download != c.File+".gz" {
			return Manifest{}, fmt.Errorf("manifest: component %s: download must be %s or %s.gz", c.Name, c.File, c.File)
		}
		if len(c.SHA256) != 64 {
			return Manifest{}, fmt.Errorf("manifest: component %s: no SHA-256 checksum", c.Name)
		}
	}
	return m, nil
}
