//go:build linux

// System test of Caspian's programs in the VM and in builds: caspian-guest and the tools it
// installs.
//
// These tests need KVM and run on the test machine. The initramfs carries caspian-guest in its
// release folder, and the tests check that a build step runs it from PATH, that the instance has
// the folder read-only at /opt/caspian with the program linked into /usr/local/bin and the
// documentation, that it installs the configured tools in the VM through the hosts of their features, and that an
// interactive login shows the welcome.
package test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestReleaseFolder(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	containerfile := filepath.Join(repo, "caspian", "image", "Containerfile")
	data, _ := os.ReadFile(containerfile)
	data = append(data, "RUN caspian-guest --version > /home/dev/guest-in-build.txt\n"...)
	if err := os.WriteFile(containerfile, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}
	// The link is the guest's: an image that kept a file of buildah's mount
	// there would keep its own file instead.
	got := e.inVM(t, "main", "cat ~/guest-in-build.txt; caspian-guest --version; readlink /usr/local/bin/caspian-guest; "+
		"touch /opt/caspian/new 2>/dev/null || echo read-only; cd /opt/caspian/share && "+
		"ls LICENSE README.md doc/agents.md doc/configuration/gitlab.md && test ! -e doc/images && echo no pictures")
	want := "caspian-guest 0.0.0-system-test\ncaspian-guest 0.0.0-system-test\n/opt/caspian/bin/caspian-guest\n" +
		"read-only\nLICENSE\nREADME.md\ndoc/agents.md\ndoc/configuration/gitlab.md\nno pictures"
	if got != want {
		t.Errorf("the build step and the VM run the release's caspian-guest, and the VM has the pages:\n%s\nwant:\n%s",
			got, want)
	}
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Error("stop main")
	}
}

func TestToolsInTheVM(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	services := "services:\n"
	for _, tool := range []string{"agy", "claude-code", "codex", "opencode", "pi"} {
		services += "  " + tool + ":\n    from: module.tools." + tool + "\n"
	}
	addLayer(t, repo, "tools", services)
	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}
	welcome := e.inVM(t, "main", "caspian-guest motd")
	for _, part := range []string{"organization1.project1.main", "0.0.0-system-test · up ",
		"notice: agy, claude-code, codex, opencode and pi are not installed: caspian-guest tools install"} {
		if !strings.Contains(welcome, part) {
			t.Errorf("the welcome has %q:\n%s", part, welcome)
		}
	}
	// Each tool's installer reaches only the hosts of its feature and of
	// Caspian's defaults.
	host := "organization1.project1.main.caspian"
	out, stderr, ok := e.ssh(t, host, "caspian-guest tools install")
	if !ok {
		log, _ := e.run(t, "-C", repo, "net", "log", "main")
		t.Fatalf("caspian-guest tools install:\n%s\n%s\nnet log:\n%s", out, stderr, log)
	}
	versions := e.inVM(t, "main", "bash -lc 'agy --version && claude --version && codex --version && "+
		"opencode --version && pi --version' 2>&1")
	if lines := strings.Split(versions, "\n"); len(lines) < 5 {
		t.Errorf("each tool runs:\n%s", versions)
	}
	// The agents depend on git and the network tools, which came with them.
	if got := e.inVM(t, "main", "command -v git ip nc dig | wc -l"); got != "4" {
		t.Errorf("git, ip, nc and dig are installed: %q", got)
	}
	if welcome := e.inVM(t, "main", "caspian-guest motd"); strings.Contains(welcome, "notice:") {
		t.Errorf("with every tool installed, the welcome has no notice:\n%s", welcome)
	}
	// An interactive login on a terminal shows the welcome, in color;
	// ~/.hushlogin turns it off.
	colors := regexp.MustCompile("\x1b\\[[0-9;]*m")
	login := func() string {
		out, _ := e.sshCommand(host, "bash -lic true", "-tt", "-o", "LogLevel=ERROR").CombinedOutput()
		if !colors.Match(out) {
			t.Errorf("a terminal gets the welcome's colors:\n%s", out)
		}
		return colors.ReplaceAllString(string(out), "")
	}
	if got := login(); !strings.Contains(got, "█▀▀░█▀█░█▀▀") {
		t.Errorf("an interactive login shows the welcome:\n%s", got)
	}
	e.inVM(t, "main", "touch ~/.hushlogin")
	if out, _ := e.sshCommand(host, "bash -lic true", "-tt", "-o", "LogLevel=ERROR").CombinedOutput(); strings.Contains(
		colors.ReplaceAllString(string(out), ""), "█▀▀░█▀█░█▀▀") {
		t.Errorf("~/.hushlogin turns the welcome off:\n%s", out)
	}
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Error("stop main")
	}
}

func TestToolsInTheImage(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	// The image has its own copy of pi's script, which only marks that it ran,
	// so the build needs no Node.js. It differs at every run, so the shared
	// build cache never has the install step that follows it.
	script := fmt.Sprintf("# test run %d\n", time.Now().UnixNano()) +
		". \"$CASPIAN_BASE\"\ninstall() { touch \"$HOME/image-copy-ran\"; }\n" +
		"status() { [ -e \"$HOME/image-copy-ran\" ]; }\nmain \"$@\"\n"
	if err := os.WriteFile(filepath.Join(repo, "caspian", "image", "pi.sh"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	containerfile := filepath.Join(repo, "caspian", "image", "Containerfile")
	data, _ := os.ReadFile(containerfile)
	data = append(data, "COPY --chown=dev pi.sh /home/dev/.caspian-guest/tools/pi.sh\n"+
		"ARG CASPIAN_TOOLS\nRUN caspian-guest tools install\n"...)
	if err := os.WriteFile(containerfile, data, 0o644); err != nil {
		t.Fatal(err)
	}
	// The project's entry names the tools, which the build installs.
	tools := ""
	addTool := func(name string) {
		t.Helper()
		tools += "      " + name + ": true\n"
		addLayer(t, repo, "tools", "services:\n  tools:\n    tools:\n"+tools)
	}
	addTool("pi")
	out, ok := e.timed(t, "-C", repo, "image", "build")
	if !ok || !strings.Contains(out, "Installing  pi") ||
		!strings.Contains(out, "pi runs your copy, /home/dev/.caspian-guest/tools/pi.sh") ||
		strings.Contains(out, "changed since") {
		t.Fatalf("the build installs the configured tools, with the image's copy of the script:\n%s",
			lastLines(out, 30))
	}
	// The same tools: the step comes from the cache.
	if out, ok := e.timed(t, "-C", repo, "image", "build", "--force"); !ok || strings.Contains(out, "Installing  pi") {
		t.Errorf("unchanged tools reuse the install step:\n%s", lastLines(out, 30))
	}
	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}
	if got := e.inVM(t, "main", "test -e ~/image-copy-ran && caspian-guest motd"); strings.Contains(got, "notice:") ||
		!strings.Contains(got, "organization1.project1.main") {
		t.Errorf("the image has the tool, so the welcome has no notice:\n%s", got)
	}
	// Changed tools are noticed on start, and the next build runs the step
	// again, with the new tool.
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Fatal("stop main")
	}
	addTool("codex")
	if out, ok := e.run(t, "-C", repo, "start", "main"); !ok || !strings.Contains(out, "the tools it installs changed") {
		t.Errorf("changed tools are noticed on start:\n%s", out)
	}
	out, ok = e.timed(t, "-C", repo, "image", "build", "--force")
	if !ok || !strings.Contains(out, "Installing  codex") || !strings.Contains(out, "Installing  pi") {
		t.Errorf("changed tools run the install step again:\n%s", lastLines(out, 30))
	}
	if got := e.inVM(t, "main", "bash -lc 'codex --version'"); !strings.Contains(got, "codex") {
		t.Errorf("the recreated instance has Codex from its image: %q", got)
	}
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Error("stop main")
	}
}
