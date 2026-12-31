// Package image keeps project images: the store, and builds in the builder VM.
//
// An image is a folder $state/images/<name>/<version>/ in its org's state, holding the read-only
// ext4 disk, its description, and the build's log and connection log.
//
// Key responsibilities:
//
//   - References: [ParseRef] reads name:version or org/name:version.
//   - Store: [Store] reads, lists and removes images, and finds the instances that use one, so an
//     image in use is never removed.
package image

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"caspian/internal/state"
	"caspian/internal/ui"
)

// Files of an image's folder.
const (
	DiskFile     = "image.ext4"
	InfoFile     = "image.json"
	BuildLogFile = "build.log"
	NetLogFile   = "net.log"
)

// WorkPrefix starts the folder next to an image's in which a build of it
// happens: .building-<version>, moved into place once the build succeeded.
const WorkPrefix = ".building-"

// BuilderComponents are the components the builder VM starts with, which its
// sandbox record names.
var BuilderComponents = []string{"kernel", "initramfs", "cloud-hypervisor", "builder"}

// BaseImage is the org's base image, which a project's Containerfile can start
// from. The builder builds it (see base.go). Its name says its generation,
// which changes only when the base loses something or breaks what it
// promised, and its system with its version.
const BaseImage = "caspian/1/ubuntu:26.04"

// instanceFile is an instance's record, which names the image it uses.
const instanceFile = "instance.json"

// namePattern is what an image's name and version may contain, so that each
// is one folder name.
var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// Ref names an image: org/name:version.
type Ref struct {
	Org     string
	Name    string
	Version string
}

// String writes the reference as org/name:version.
func (r Ref) String() string { return r.Org + "/" + r.Name + ":" + r.Version }

// ParseRef reads "name:version" (in the given org) or "org/name:version".
// Registry references (with a host name) are not supported yet.
func ParseRef(text, org string) (Ref, error) {
	if before, after, ok := strings.Cut(text, "/"); ok {
		org, text = before, after
	}
	name, version, ok := strings.Cut(text, ":")
	if !ok || !namePattern.MatchString(name) || !namePattern.MatchString(version) || !namePattern.MatchString(org) {
		return Ref{}, fmt.Errorf("image %q: want name:version or org/name:version, in lower-case letters, "+
			"digits, '.', '-' and '_'; images from registries are not supported yet", text)
	}
	return Ref{Org: org, Name: name, Version: version}, nil
}

// Info describes a built image (image.json).
type Info struct {
	Org     string `json:"org"`
	Name    string `json:"name"`
	Version string `json:"version"`
	// Hash is the SHA-256 of the Containerfile and its build context.
	Hash string `json:"hash"`
	// Containerfile is the Containerfile it was built from.
	Containerfile string `json:"containerfile"`
	// Built is when the build finished.
	Built time.Time `json:"built"`
	// BuildSeconds is how long the build took, with the builder VM's start.
	BuildSeconds float64 `json:"build_seconds"`
	// Size is the size of the image's disk in bytes.
	Size int64 `json:"size"`
	// Caspian is the version of Caspian that built it.
	Caspian string `json:"caspian"`
	// DevUID and DevGID are the dev user's uid and gid in the image, which
	// shared folders show the host user's files as owned by; 0 when the
	// build reported none.
	DevUID int `json:"dev_uid,omitempty"`
	DevGID int `json:"dev_gid,omitempty"`
	// ImageID is Buildah's ID of the built image (sha256): two builds of the
	// same Containerfile and context share Hash, and differ here when a step
	// ran again (--no-cache) and fetched other packages.
	ImageID string `json:"image_id,omitempty"`
}

// Ref returns the image's reference.
func (i Info) Ref() Ref { return Ref{Org: i.Org, Name: i.Name, Version: i.Version} }

// Store is the image store of a machine.
type Store struct {
	Paths state.Paths
}

// Dir is an image's folder.
func (s Store) Dir(r Ref) string { return filepath.Join(s.Paths.Images(r.Org), r.Name, r.Version) }

// Disk is an image's read-only disk.
func (s Store) Disk(r Ref) string { return filepath.Join(s.Dir(r), DiskFile) }

// Get reads an image's description; an image that was never built gives an
// error that wraps fs.ErrNotExist.
func (s Store) Get(r Ref) (Info, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir(r), InfoFile))
	if err != nil {
		return Info{}, err
	}
	var info Info
	if err := json.Unmarshal(data, &info); err != nil {
		return Info{}, fmt.Errorf("%s: %w", filepath.Join(s.Dir(r), InfoFile), err)
	}
	return info, nil
}

// List returns every image of every org, sorted by reference.
func (s Store) List() ([]Info, error) {
	paths, err := filepath.Glob(filepath.Join(s.Paths.State, "*", "images", "*", "*", InfoFile))
	if err != nil {
		return nil, err
	}
	var infos []Info
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var info Info
		if err := json.Unmarshal(data, &info); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		infos = append(infos, info)
	}
	slices.SortFunc(infos, func(a, b Info) int { return strings.Compare(a.Ref().String(), b.Ref().String()) })
	return infos, nil
}

// UsedBy returns the instances (org/project/name) whose record names the
// image.
func (s Store) UsedBy(r Ref) ([]string, error) {
	records, err := filepath.Glob(filepath.Join(s.Paths.OrgState(r.Org), "*", "*", instanceFile))
	if err != nil {
		return nil, err
	}
	var users []string
	for _, path := range records {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var record struct {
			Image string `json:"image"`
		}
		if err := json.Unmarshal(data, &record); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if record.Image == r.String() {
			instance := filepath.Dir(path)
			users = append(users, r.Org+"."+filepath.Base(filepath.Dir(instance))+"."+filepath.Base(instance))
		}
	}
	return users, nil
}

// Remove deletes an image that no instance uses.
func (s Store) Remove(r Ref) error {
	if _, err := s.Get(r); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("there is no image %s", r)
	} else if err != nil {
		return err
	}
	users, err := s.UsedBy(r)
	if err != nil {
		return err
	}
	if len(users) > 0 {
		return ui.WithHelp(fmt.Errorf("image %s is used by %s", r, strings.Join(users, ", ")),
			"remove them with `caspian rm`, or recreate them on another version first")
	}
	return os.RemoveAll(s.Dir(r))
}
