//go:build linux

// System test of shared folders over virtiofs.
//
// These tests need KVM and run on the test machine. They check that a missing host folder stops
// `create` until --create-mount-folders, and that one cache folder is shared by two instances at
// once, in both directions, and survives recreate. dev has a uid other than the host user's, as
// on most desktops, and still owns the shared files.
package test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSharedFolders(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	// A folder of its own in the org's cache, which the tests may share.
	folder := fmt.Sprintf("shared-%d", time.Now().UnixNano())
	host := filepath.Join(e.cache, "caspian", "organization1", folder)
	t.Cleanup(func() { _ = os.RemoveAll(host) })
	addLayer(t, repo, "mounts", "mounts:\n  folders: [$cache/"+folder+":/cache/shared]\n")
	containerfile := filepath.Join(repo, "caspian", "image", "Containerfile")
	data, _ := os.ReadFile(containerfile)
	if !strings.Contains(string(data), "useradd -m ") {
		t.Fatal("the example Containerfile no longer creates dev with useradd -m")
	}
	data = []byte(strings.Replace(string(data), "useradd -m ", "useradd -m -u 1500 ", 1))
	if err := os.WriteFile(containerfile, data, 0o644); err != nil {
		t.Fatal(err)
	}
	declareInstance(t, repo, "instance1", "")

	out, ok := e.created(t, "-C", repo, "create", "main")
	if ok || !strings.Contains(out, "$cache/"+folder+" ("+host+") is missing on the host.") ||
		!strings.Contains(out, "Run with --create-mount-folders to create it.") {
		t.Fatal("a missing mount folder stops create and is named")
	}
	if out, _ := e.run(t, "-C", repo, "status"); strings.Contains(out, "organization1.project1.main") {
		t.Error("the refused create created no instance")
	}
	if out, ok := e.created(t, "-C", repo, "create", "main", "--create-mount-folders"); !ok ||
		!strings.Contains(out, "Created  $cache/"+folder) {
		t.Fatal("create main --create-mount-folders")
	}
	if _, ok := e.created(t, "-C", repo, "create", "instance1"); !ok {
		t.Fatal("create instance1")
	}

	// Both instances see the same folder, and so does the host.
	e.inVM(t, "main", "echo from-main > /cache/shared/main.txt && mkdir /cache/shared/dir")
	got := e.inVM(t, "instance1", "cat /cache/shared/main.txt && echo from-instance1 > /cache/shared/dir/instance1.txt")
	if got != "from-main" {
		t.Errorf("instance1 reads %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(host, "dir", "instance1.txt")); string(got) != "from-instance1\n" {
		t.Errorf("the host reads %q", got)
	}
	if err := os.WriteFile(filepath.Join(host, "host.txt"), []byte("from-host\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := e.inVM(t, "main", "cat /cache/shared/host.txt"); got != "from-host" {
		t.Errorf("main reads %q", got)
	}
	// dev owns what the host user owns; whatever the guest writes, as dev
	// or as root, belongs to the host user.
	e.inVM(t, "main", "sudo touch /cache/shared/root.txt")
	owners := e.inVM(t, "main", "id -u && stat -c '%U:%G %n' /cache/shared /cache/shared/main.txt "+
		"/cache/shared/host.txt /cache/shared/root.txt && findmnt -n -o FSTYPE,SOURCE /cache/shared")
	t.Logf("in the VM:\n%s", owners)
	if !strings.HasPrefix(owners, "1500\n") || strings.Count(owners, "dev:dev") != 4 {
		t.Error("dev (uid 1500) owns the shared files in the VM")
	}
	for _, name := range []string{"main.txt", "root.txt", "dir/instance1.txt"} {
		info, err := os.Stat(filepath.Join(host, name))
		if err != nil {
			t.Fatal(err)
		}
		if stat := info.Sys().(*syscall.Stat_t); int(stat.Uid) != os.Getuid() || int(stat.Gid) != os.Getgid() {
			t.Errorf("%s belongs to %d:%d on the host, not to the host user", name, stat.Uid, stat.Gid)
		}
	}

	if _, ok := e.timed(t, "-C", repo, "recreate", "main", "--force"); !ok {
		t.Fatal("recreate main")
	}
	if got := e.inVM(t, "main", "cat /cache/shared/dir/instance1.txt"); got != "from-instance1" {
		t.Errorf("after recreate, main reads %q", got)
	}
	for _, name := range []string{"main", "instance1"} {
		if _, ok := e.run(t, "-C", repo, "stop", name); !ok {
			t.Errorf("stop %s", name)
		}
	}
}
