//go:build linux

// System test of the image's boot hooks.
//
// These tests need KVM and run on the test machine. The image copies scripts into
// /etc/caspian/boot.d/, and the test checks that the guest runs them at every boot, as root, with
// the configuration in place and before sshd starts, that a hook may leave a service running,
// and that a failing one is logged without stopping the boot.
package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBootHooks(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	hooks := map[string]string{
		// Records who it runs as, that the configuration is there and that
		// sshd is not yet, and leaves a service running.
		"10-record": "#!/bin/sh\n" +
			"grep -q 'layers, most general first' /etc/caspian/config.yaml && config=config\n" +
			"if pgrep -x sshd >/dev/null; then sshd=sshd-up; else sshd=sshd-down; fi\n" +
			"echo \"$(id -un) $config $sshd\" >> /run/hooks-ran\n" +
			"nohup sleep 600 >/dev/null 2>&1 &\n",
		"20-broken": "#!/bin/sh\necho 'something is wrong' >&2\nexit 3\n",
		"30-after":  "#!/bin/sh\necho after >> /run/hooks-ran\n",
	}
	dir := filepath.Join(repo, "caspian", "image", "hooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, script := range hooks {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	containerfile := filepath.Join(repo, "caspian", "image", "Containerfile")
	data, _ := os.ReadFile(containerfile)
	data = append(data, "COPY --chmod=755 hooks/ /etc/caspian/boot.d/\n"...)
	if err := os.WriteFile(containerfile, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}
	ran := "cat /run/hooks-ran; pgrep -x sleep >/dev/null && echo service-running"
	if got := e.inVM(t, "main", ran); got != "root config sshd-down\nafter\nservice-running" {
		t.Errorf("the hooks ran in order, as root, with the configuration, before sshd: %q", got)
	}
	if out, _ := e.run(t, "-C", repo, "logs", "main"); !strings.Contains(out, "something is wrong") ||
		!strings.Contains(out, "boot hook 20-broken: exit status 3; the boot goes on") {
		t.Error("logs show a failing hook's output and status")
	}
	// At every boot: /run is new, and the hooks run again.
	if _, ok := e.timed(t, "-C", repo, "restart", "main"); !ok {
		t.Fatal("restart main")
	}
	if got := e.inVM(t, "main", ran); got != "root config sshd-down\nafter\nservice-running" {
		t.Errorf("after restart, the hooks ran again: %q", got)
	}
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Error("stop main")
	}
}
