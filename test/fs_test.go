//go:build linux

// System test of an instance's files.
//
// These tests need KVM and run on the test machine. They check `caspian fs ls`, `cat` and `cp` in
// both directions, files and folders, and `fs mount` with SSHFS, which `fs umount` and `stop`
// undo.
package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mounted reports whether dir is a mount point on this machine.
func mounted(dir string) bool {
	data, _ := os.ReadFile("/proc/self/mounts")
	return strings.Contains(string(data), " "+dir+" ")
}

func TestFiles(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}
	e.inVM(t, "main", "mkdir -p /work/dir && echo hello > /work/dir/a.txt")

	if out, ok := e.run(t, "-C", repo, "fs", "ls", "main:/work/dir"); !ok || !strings.Contains(out, "a.txt") {
		t.Error("fs ls lists the folder")
	}
	if out, ok := e.run(t, "-C", repo, "fs", "cat", "main:/work/dir/a.txt"); !ok || out != "hello\n" {
		t.Errorf("fs cat: %q", out)
	}
	if out, ok := e.run(t, "-C", repo, "fs", "cat", "main:/work/missing"); ok || !strings.Contains(out, "No such file") {
		t.Error("fs cat of a missing file fails with cat's message")
	}

	// cp: a folder from the instance, a file and a folder to it.
	local := t.TempDir()
	if _, ok := e.run(t, "-C", repo, "fs", "cp", "main:/work/dir", filepath.Join(local, "copy")); !ok {
		t.Fatal("fs cp from the instance")
	}
	if got, _ := os.ReadFile(filepath.Join(local, "copy", "a.txt")); string(got) != "hello\n" {
		t.Errorf("copied folder: %q", got)
	}
	if err := os.MkdirAll(filepath.Join(local, "tree", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "tree", "sub", "b.txt"), []byte("from the host\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.run(t, "-C", repo, "fs", "cp", filepath.Join(local, "tree"), "main:/work/tree"); !ok {
		t.Fatal("fs cp of a folder to the instance")
	}
	if _, ok := e.run(t, "-C", repo, "fs", "cp", filepath.Join(local, "tree", "sub", "b.txt"), "main:/work/b.txt"); !ok {
		t.Fatal("fs cp of a file to the instance")
	}
	if got := e.inVM(t, "main", "cat /work/tree/sub/b.txt /work/b.txt"); got != "from the host\nfrom the host" {
		t.Errorf("copied to the instance: %q", got)
	}

	// mount: the default folder, read and write through it, list, umount.
	dir := filepath.Join(e.home, ".caspian", "mounts", "organization1", "project1", "main", "work")
	out, ok := e.run(t, "-C", repo, "fs", "mount", "main:/work")
	if !ok || !strings.Contains(out, "Mounted  organization1.project1.main:/work  at "+dir) {
		t.Fatal("fs mount main:/work")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "dir", "a.txt")); string(got) != "hello\n" || !mounted(dir) {
		t.Errorf("read through the mount: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "c.txt"), []byte("through sshfs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := e.inVM(t, "main", "cat /work/c.txt && stat -c %U /work/c.txt"); got != "through sshfs\ndev" {
		t.Errorf("written through the mount: %q", got)
	}
	if out, _ := e.run(t, "-C", repo, "fs", "mount"); !strings.Contains(out, "organization1.project1.main:/work  "+dir) {
		t.Error("fs mount lists the mount")
	}
	if out, ok := e.run(t, "-C", repo, "fs", "umount", "main:/work"); !ok || !strings.Contains(out, "Unmounted") ||
		mounted(dir) {
		t.Error("fs umount")
	}

	// A mount is a connection: stop waits for it, and stop --now unmounts what is still mounted.
	if _, ok := e.run(t, "-C", repo, "fs", "mount", "main:/work"); !ok || !mounted(dir) {
		t.Fatal("fs mount again")
	}
	if out, ok := e.run(t, "-C", repo, "stop", "main"); !ok ||
		!strings.Contains(out, "when 1 connection closes: mount") || !mounted(dir) {
		t.Errorf("stop with a folder mounted waits for the mount:\n%s", out)
	}
	if out, ok := e.run(t, "-C", repo, "stop", "--now", "main"); !ok ||
		!strings.Contains(out, "Unmounted  organization1.project1.main:/work") || mounted(dir) {
		t.Errorf("stop --now unmounts the instance's mounts:\n%s", out)
	}
	// The file commands start a stopped instance, which stops again when they end.
	if out, ok := e.run(t, "-C", repo, "fs", "ls", "main:/work"); !ok || !strings.Contains(out, "Started") {
		t.Errorf("fs ls on a stopped instance starts it:\n%s", out)
	}
	// A mount starts a stopped instance too, and keeps it running until the folder is unmounted.
	e.waitState(t, "main", "stopped")
	if _, ok := e.run(t, "-C", repo, "fs", "mount", "main:/work"); !ok || !mounted(dir) {
		t.Fatal("fs mount on a stopped instance")
	}
	e.waitConnections(t, "main", "mount")
	if _, ok := e.run(t, "-C", repo, "fs", "umount", "main:/work"); !ok || mounted(dir) {
		t.Fatal("fs umount")
	}
	e.waitState(t, "main", "stopped")
}
