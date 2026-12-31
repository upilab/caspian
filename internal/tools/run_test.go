// Tests for running the tools' scripts and for the edited copies.
//
// The scripts run with sh and stand-ins for curl, sudo, apt-get and the tools' own programs, so
// the tests need neither the network nor a VM; jq must be installed, as in the images.
//
// Key responsibilities:
//
//   - Claude Code: the settings it needs, written before its installer, and the user's own kept.
//   - Versions: a pinned version reaches the installer, and a tool that cannot pin refuses it.
//   - Agents: agy, Codex, OpenCode and pi install and update as expected.
//   - Rounds: what the tools depend on is installed first, with one run of apt-get and one
//     cleaning after; an installed tool stays as it is, and update runs it again.
//   - Edits: the edited copy runs instead, says when the built-in script changed, and goes with
//     reset; diff shows the change.

package tools

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// standIns are the commands that the scripts find first on PATH. curl
// writes an installer that records its arguments, or Codex's archive; id
// reports a non-root user so tests run through the sudo stand-in even when
// go test runs as root in CI; sudo runs the apt-get stand-in, and only
// records anything else, so a test never changes the machine; apt-get
// records what it installs and puts a stand-in for each command there.
var standIns = map[string]string{
	"id": "#!/bin/sh\necho 1000\n",
	"curl": `#!/bin/sh
while [ $# -gt 0 ]; do
	case "$1" in
	-o) out=$2; shift ;;
	-*) ;;
	*) url=$1 ;;
	esac
	shift
done
case "$url" in
*.tar.gz)
	name=$(basename "$url" .tar.gz)
	dir=$(mktemp -d)
	printf '#!/bin/sh\necho codex\n' >"$dir/$name"
	chmod 755 "$dir/$name"
	tar -czf "$out" -C "$dir" "$name"
	;;
*)
	{
		echo '#!/bin/sh'
		echo '[ -e "$HOME/.claude.json" ] && touch "$HOME/installer-saw-settings"'
		echo "echo \"$url \$*\" >>\"\$HOME/installer-ran\""
	} >"$out"
	;;
esac
`,
	"sudo": `#!/bin/sh
[ "$1" = -n ] && shift
case "$1" in
apt-get | env) exec "$@" ;;
*) echo "sudo $*" >>"$HOME/sudo-ran" ;;
esac
`,
	"update-ca-certificates": "#!/bin/sh\n",
	"npm": `#!/bin/sh
echo "npm $*" >>"$HOME/npm-ran"
case "$*" in
*pi-coding-agent*)
	mkdir -p "$HOME/.local/bin"
	printf '#!/bin/sh\n' >"$HOME/.local/bin/pi"
	chmod 755 "$HOME/.local/bin/pi"
	;;
esac
`,
	"node":   "#!/bin/sh\n",
	"claude": "#!/bin/sh\n",
	"agy": `#!/bin/sh
echo "agy $*" >>"$HOME/agy-ran"
`,
	"apt-get": `#!/bin/sh
echo "apt-get $*" >>"$HOME/apt-ran"
for arg; do
	case "$arg" in
	nodejs) command=node ;;
	iproute2) command=ip ;;
	netcat-openbsd) command=nc ;;
	bind9-dnsutils) command=dig ;;
	procps) command=ps ;;
	-* | install | update) continue ;;
	*) command=$arg ;;
	esac
	printf '#!/bin/sh\n' >"$(dirname "$0")/$command"
	chmod 755 "$(dirname "$0")/$command"
done
`,
}

// systemTools are the system's commands that the scripts and stand-ins use.
// Only these and the stand-ins are on the scripts' PATH, so a test never runs
// the machine's own node, npm or apt-get.
var systemTools = []string{
	"basename", "bash", "cat", "chmod", "dirname", "env", "gzip", "install", "jq", "ln", "mkdir", "mktemp",
	"readlink", "rm", "sh", "tar", "touch", "uname",
}

// testRunner returns a runner whose scripts find the stand-ins, except
// those left out, and the system tools, in a home that holds files (path
// relative to the home, content).
func testRunner(t *testing.T, files map[string]string, without ...string) (Runner, *strings.Builder) {
	t.Helper()
	home, stubs, system := t.TempDir(), t.TempDir(), t.TempDir()
	for _, name := range systemTools {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Skipf("the tools' scripts need %s", name)
		}
		if err := os.Symlink(path, filepath.Join(system, name)); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range files {
		full := filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range standIns {
		if slices.Contains(without, name) {
			continue
		}
		if err := os.WriteFile(filepath.Join(stubs, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var out strings.Builder
	return Runner{Home: home, Version: "0.0.0-test", Out: &out, Err: &out,
		Env: []string{"HOME=" + home, "PATH=" + stubs + ":" + system}}, &out
}

// fileIn returns the content of a file in home, or "" when it is missing.
func fileIn(home, path string) string {
	data, _ := os.ReadFile(filepath.Join(home, path))
	return string(data)
}

// exists reports whether a file is in home.
func exists(home, path string) bool {
	_, err := os.Lstat(filepath.Join(home, path))
	return err == nil
}

// jsonIn decodes a JSON file in home.
func jsonIn(t *testing.T, home, path string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(fileIn(home, path)), &v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return v
}

func TestClaudeCodeSettings(t *testing.T) {
	r, out := testRunner(t, nil)
	if err := r.Run(Tool{Name: "claude-code"}, "install"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	state := jsonIn(t, r.Home, ".claude.json")
	if state["hasCompletedOnboarding"] != true || state["theme"] != "dark-ansi" || len(state) != 2 {
		t.Errorf("~/.claude.json: %v", state)
	}
	settings := jsonIn(t, r.Home, ".claude/settings.json")
	want := `{"pluginConfigs":{"agents-md@builtin":{"options":{"instructionFiles":"claude-md-and-agents-md"}}}}`
	if got, _ := json.Marshal(settings); string(got) != want {
		t.Errorf("~/.claude/settings.json: %s", got)
	}
	if got := fileIn(r.Home, "installer-ran"); got != "https://claude.ai/install.sh \n" {
		t.Errorf("the installer ran with no version: %q", got)
	}
	if !exists(r.Home, "installer-saw-settings") {
		t.Error("the settings are written before the installer runs")
	}
}

func TestClaudeCodeKeepsTheUsersSettings(t *testing.T) {
	r, out := testRunner(t, map[string]string{
		".claude.json":          `{"theme": "light", "numStartups": 7}`,
		".claude/settings.json": `{"permissions": {"defaultMode": "acceptEdits"}}`,
	})
	if err := r.Run(Tool{Name: "claude-code"}, "install"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	state := jsonIn(t, r.Home, ".claude.json")
	if state["theme"] != "light" || state["numStartups"] != 7.0 || state["hasCompletedOnboarding"] != true {
		t.Errorf("the user's theme and state stay, and the first run counts as done: %v", state)
	}
	settings := jsonIn(t, r.Home, ".claude/settings.json")
	if settings["permissions"] == nil || settings["pluginConfigs"] == nil {
		t.Errorf("the user's settings stay beside Caspian's: %v", settings)
	}
}

func TestPinnedVersions(t *testing.T) {
	r, out := testRunner(t, nil)
	if err := r.Run(Tool{Name: "claude-code", Version: "2.1.300"}, "install"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := fileIn(r.Home, "installer-ran"); got != "https://claude.ai/install.sh 2.1.300\n" {
		t.Errorf("the installer got the version: %q", got)
	}
	err := r.Run(Tool{Name: "codex", Version: "0.1.0"}, "install")
	if err == nil || !strings.Contains(out.String(), "codex: cannot install a chosen version: remove the version "+
		"from the options of codex in the configuration") {
		t.Errorf("Codex cannot pin a version: %v\n%s", err, out)
	}
	// Installing a configured tool by name uses its options.
	r2, out2 := testRunner(t, nil, "claude")
	configured := []Tool{{Name: "claude-code", Version: "2.1.300"}}
	if err := r2.Each("install", []string{"claude-code"}, configured); err != nil {
		t.Fatalf("%v\n%s", err, out2)
	}
	if got := fileIn(r2.Home, "installer-ran"); got != "https://claude.ai/install.sh 2.1.300\n" {
		t.Errorf("install by name picks up the tool's options: %q", got)
	}
}

func TestOtherToolsInstall(t *testing.T) {
	r, out := testRunner(t, nil)
	for _, name := range []string{"agy", "codex", "opencode", "pi"} {
		if err := r.Run(Tool{Name: name}, "install"); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
	if got := fileIn(r.Home, "installer-ran"); !strings.Contains(got, "https://antigravity.google/cli/install.sh") {
		t.Errorf("agy runs its install script: %q", got)
	}
	if err := r.Run(Tool{Name: "agy"}, "update"); err != nil || fileIn(r.Home, "agy-ran") != "agy update\n" {
		t.Errorf("agy update uses agy's own updater: %v (%q)", err, fileIn(r.Home, "agy-ran"))
	}
	if fileIn(r.Home, ".local/bin/codex") == "" {
		t.Error("Codex's program is in ~/.local/bin")
	}
	if got := fileIn(r.Home, "npm-ran"); !strings.Contains(got, "npm install --global") {
		t.Errorf("pi comes from npm: %q", got)
	}
}

func TestEditedCopy(t *testing.T) {
	r, out := testRunner(t, nil)
	if err := r.Edit("pi"); err != nil {
		t.Fatal(err)
	}
	copied := fileIn(r.Home, ".caspian-guest/tools/pi.sh")
	if !strings.HasPrefix(copied, "# Your copy of caspian-guest 0.0.0-test's script for pi") {
		t.Errorf("the copy says what it is:\n%s", copied)
	}
	if !exists(r.Home, ".caspian-guest/tools/base.sh") {
		t.Error("edit writes base.sh beside the tool script")
	}
	edited := strings.Replace(copied, "    npm install", "    touch \"$HOME/edited-ran\"\n    npm install", 1)
	if err := os.WriteFile(r.EditedPath("pi"), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	// Running the edited script directly (without caspian-guest's env) works via base.sh beside it.
	direct := exec.Command("sh", r.EditedPath("pi"), "install")
	direct.Dir = r.Home
	direct.Env = r.Env
	if directOut, err := direct.CombinedOutput(); err != nil || !exists(r.Home, "edited-ran") {
		t.Fatalf("direct run of edited script: %v\n%s", err, directOut)
	}
	_ = os.Remove(filepath.Join(r.Home, "edited-ran"))
	out.Reset()
	if err := r.Run(Tool{Name: "pi"}, "install"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !exists(r.Home, "edited-ran") || !strings.Contains(out.String(), "pi runs your copy") ||
		strings.Contains(out.String(), "changed since") {
		t.Errorf("the copy runs, and says so:\n%s", out)
	}
	// A copy of an older built-in script.
	older := strings.Replace(edited, builtInMark, builtInMark+"0", 1)
	if err := os.WriteFile(r.EditedPath("pi"), []byte(older), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := r.Run(Tool{Name: "pi"}, "install"); err != nil || !strings.Contains(out.String(),
		"pi's built-in script changed since you copied it") || !strings.Contains(out.String(),
		"`caspian-guest tools diff pi` shows how") {
		t.Errorf("a run says when the built-in script changed: %v\n%s", err, out)
	}
	out.Reset()
	if err := r.Diff("pi"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "+    touch \"$HOME/edited-ran\"") || strings.Contains(out.String(), "Your copy") {
		t.Errorf("diff shows the change, without the copy's header:\n%s", out)
	}
	if err := r.Reset("pi"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(r.EditedPath("pi")); err == nil {
		t.Error("reset deletes the copy")
	}
	if exists(r.Home, ".caspian-guest/tools/base.sh") {
		t.Error("reset removes base.sh when no edited copies remain")
	}
}

func TestDownloadNeedsCurl(t *testing.T) {
	r, out := testRunner(t, nil, "curl")
	err := r.Run(Tool{Name: "codex"}, "install")
	if err == nil || !strings.Contains(out.String(), "download needs curl: add it to install_depends") {
		t.Errorf("download without curl reports the missing dependency: %v\n%s", err, out)
	}
}

func TestEachAndMissing(t *testing.T) {
	r, out := testRunner(t, nil, "node")
	if err := r.Each("install", nil, nil); err != nil ||
		!strings.Contains(out.String(), "the configuration names no tool") {
		t.Errorf("with no tool named or configured, a note and no error: %v\n%s", err, out)
	}
	configured := []Tool{{Name: "claude-code"}, {Name: "pi"}}
	if got := r.Missing(configured); !slices.Equal(got, []string{"claude-code", "pi"}) {
		t.Errorf("Missing = %v: claude is there, but not Git and the network tools it depends on", got)
	}
	if err := r.Each("install", []string{"pi"}, nil); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := r.Missing(configured); len(got) != 0 {
		t.Errorf("pi brought Git and the network tools, which Claude Code depends on too: %v", got)
	}
}

func TestEachInstallsWhatToolsDependOnOnce(t *testing.T) {
	r, out := testRunner(t, nil, "node", "npm")
	if err := r.Each("install", []string{"pi", "codex", "developer-basic"}, nil); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// One run of apt-get for the three, each package once (curl is a
	// stand-in, and bash completion's script may be the system's), and one
	// cleaning.
	ran := strings.Split(strings.TrimSpace(fileIn(r.Home, "apt-ran")), "\n")
	install, ok := strings.CutPrefix(ran[len(ran)-1], "apt-get install -y -q --no-install-recommends ")
	packages := strings.Fields(strings.TrimSuffix(install, " bash-completion"))
	want := []string{"git", "iproute2", "netcat-openbsd", "bind9-dnsutils", "nodejs", "npm", "vim", "nano", "less",
		"wget", "procps"}
	if len(ran) != 2 || ran[0] != "apt-get update -q" || !ok || !slices.Equal(packages, want) {
		t.Errorf("apt-get ran:\n%s\nwant one install of %v", strings.Join(ran, "\n"), want)
	}
	if got := fileIn(r.Home, "sudo-ran"); got != "sudo sh -c apt-get clean && rm -rf /var/lib/apt/lists/*\n" {
		t.Errorf("apt-get's caches are cleaned once, after, as root: %q", got)
	}
	for _, line := range []string{"Installing  git iproute2", "Installed  pi", "Installed  codex",
		"Installed  developer-basic"} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("the round says %q:\n%s", line, out)
		}
	}
	if strings.Index(out.String(), "Installing  git") > strings.Index(out.String(), "Installing  pi") {
		t.Errorf("the dependencies come first:\n%s", out)
	}
}

func TestEachLeavesAnInstalledToolAndUpdatesIt(t *testing.T) {
	r, out := testRunner(t, nil, "node")
	if err := r.Each("install", []string{"pi"}, nil); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	ran := func(file string) int { return strings.Count(fileIn(r.Home, file), "\n") }
	apt, npm := ran("apt-ran"), ran("npm-ran")
	out.Reset()
	if err := r.Each("install", []string{"pi"}, nil); err != nil || !strings.Contains(out.String(),
		"Installed  pi  already; caspian-guest tools update pi updates it") || ran("apt-ran") != apt ||
		ran("npm-ran") != npm {
		t.Errorf("a second install changes nothing: %v\n%s", err, out)
	}
	// Git is gone, as after `caspian recreate` with pi in the home: install
	// brings it back and leaves pi.
	stubs, _, _ := strings.Cut(strings.TrimPrefix(r.Env[1], "PATH="), ":")
	if err := os.Remove(filepath.Join(stubs, "git")); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := r.Each("install", []string{"pi"}, nil); err != nil || !strings.Contains(out.String(),
		"Installed  pi  with what it depends on") || ran("npm-ran") != npm ||
		!strings.HasSuffix(fileIn(r.Home, "apt-ran"), "--no-install-recommends git\n") {
		t.Errorf("a missing dependency comes back without the tool: %v\n%s", err, out)
	}
	out.Reset()
	if err := r.Each("update", []string{"pi"}, nil); err != nil || !strings.Contains(out.String(), "Updated  pi") ||
		ran("npm-ran") == npm {
		t.Errorf("update runs pi again: %v\n%s", err, out)
	}
}
