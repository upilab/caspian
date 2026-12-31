// Tests for the paths on the host.
//
// These tests need no VM. They check the folders per org and project, the XDG defaults of
// [paths], and how paths under the home are shortened with ~ and expanded again.
package state

import (
	"path/filepath"
	"testing"
)

func TestPathsPerOrgAndProject(t *testing.T) {
	p := Paths{State: "/data/caspian/state", Cache: "/data/caspian/cache"}
	for got, want := range map[string]string{
		p.OrgState("organization1"):                 "/data/caspian/state/organization1",
		p.ProjectState("organization1", "project1"): "/data/caspian/state/organization1/project1",
		p.OrgCache("organization1"):                 "/data/caspian/cache/organization1",
		p.ProjectCache("organization1", "project1"): "/data/caspian/cache/organization1/project1",
		p.Images("organization1"):                   "/data/caspian/state/organization1/images",
	} {
		if got != filepath.FromSlash(want) {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestDefaultPathsFollowXDG(t *testing.T) {
	h := Home{User: "/home/dev", Dir: "/home/dev/.caspian"}
	t.Setenv("XDG_STATE_HOME", "/xdg/state")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("XDG_RUNTIME_DIR", "relative/is/ignored")
	p := DefaultPaths(h)
	if p.State != "/xdg/state/caspian" {
		t.Errorf("state: %s", p.State)
	}
	if p.Cache != "/home/dev/.cache/caspian" {
		t.Errorf("cache: %s", p.Cache)
	}
	if !filepath.IsAbs(p.Run) || filepath.Base(p.Run) != "caspian" {
		t.Errorf("run: %s", p.Run)
	}
}

func TestShortAndExpand(t *testing.T) {
	h := Home{User: "/home/dev", Dir: "/home/dev/.caspian"}
	if got := h.Short("/home/dev/src/project1-caspian/Containerfile"); got != "~/src/project1-caspian/Containerfile" {
		t.Errorf("short: %s", got)
	}
	if got := h.Short("/home/developer/x"); got != "/home/developer/x" {
		t.Errorf("a sibling folder is not under the home: %s", got)
	}
	if got := h.Expand("~/secrets/project1"); got != "/home/dev/secrets/project1" {
		t.Errorf("expand: %s", got)
	}
}
