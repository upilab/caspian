//go:build !linux

// Image builds on systems other than Linux.
//
// Image builds need Linux with KVM, and other systems have no backend yet, so [Build] fails.
//
// Key responsibilities:
//
//   - Builds: [Build] fails with the error that image builds need Linux with KVM.
//   - Unfinished builds: [UnfinishedBuilds] finds none, since no build runs there.

package image

import (
	"context"
	"errors"
	"io"

	"caspian/internal/config"
	"caspian/internal/selfupdate"
	"caspian/internal/state"
)

// BuildOptions say what to build.
type BuildOptions struct {
	Config   config.Config
	Home     state.Home
	Manifest selfupdate.Manifest
	Force    bool
	NoCache  bool
	Caspian  string
	// BeforeReplace is called before a new build replaces a stored version.
	BeforeReplace func() error
	Output        io.Writer
}

// UnfinishedBuilds finds none: no build runs on other systems.
func UnfinishedBuilds(state.Paths, string) ([]string, func(), error) { return nil, func() {}, nil }

// Build fails: phase 1 builds images on Linux with KVM only.
func Build(context.Context, BuildOptions) (Info, error) {
	return Info{}, errors.New("image builds need Linux with KVM")
}
