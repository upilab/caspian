// Tests for the org's base image and its part in a project image's hash.
//
// These tests need no VM. They check Caspian's default base and its files, that an org's own
// base and its changes change a project image's hash only when the Containerfile starts from the
// base, that the tools reach a Containerfile that declares its argument, and counts toward the hash
// only then, and that a context reached through a link is the folder it names.
package image

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/config"
	"caspian/internal/state"
	"caspian/internal/tools"
)

func TestDefaultBase(t *testing.T) {
	dir := t.TempDir()
	if err := WriteDefaultBase(dir, ""); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "Containerfile"))
	if err != nil || !strings.Contains(string(data), "\nFROM docker.io/library/ubuntu:26.04\n") {
		t.Errorf("the default base starts FROM docker.io/library/ubuntu:26.04: %v", err)
	}
	// The AI tools come from caspian-guest, which the release mounts.
	if strings.Contains(string(data), "caspian-install") {
		t.Error("the default base has no installer of its own")
	}
	script := filepath.Join(dir, "caspian-prompt.sh")
	wantOK := `\[\033[01;36m\]▌\[\033[00m\] \[\033[01;36m\]\h\[\033[00m\] \[\033[01;34m\]\w\[\033[00m\] ` +
		`\[\033[01;36m\]❯\[\033[00m\] `
	wantErr := `\[\033[01;31m\]▌\[\033[00m\] \[\033[01;36m\]\h\[\033[00m\] \[\033[01;34m\]\w\[\033[00m\] ` +
		`\[\033[01;31m\]❯\[\033[00m\] `
	wantPlain := `▌ \h \w ❯ `
	runPrompt := func(prep, noColor string) string {
		t.Helper()
		home := t.TempDir()
		code := `. "$1"; ` + prep + `; eval "$PROMPT_COMMAND"; rc=$?; printf '%s|%d' "$PS1" "$rc"`
		cmd := exec.Command("bash", "-ic", code, "bash", script)
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "TERM=xterm-256color"}
		if noColor != "" {
			cmd.Env = append(cmd.Env, "NO_COLOR="+noColor)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("bash: %v\n%s", err, out)
		}
		return string(out)
	}
	if got := runPrompt("true", ""); !strings.HasSuffix(got, wantOK+"|0") {
		t.Errorf("exit 0 gives cyan accent bar prompt: %q", got)
	}
	if got := runPrompt("false", ""); !strings.HasSuffix(got, wantErr+"|1") {
		t.Errorf("exit 1 turns accent bar and arrow red and preserves exit code: %q", got)
	}
	if got := runPrompt("true", "1"); !strings.HasSuffix(got, wantPlain+"|0") {
		t.Errorf("NO_COLOR gives plain accent bar prompt: %q", got)
	}
}

// projectWithBase writes a setup repository whose Containerfile is containerfile,
// and returns its configuration.
func projectWithBase(t *testing.T, containerfile string) config.Config {
	t.Helper()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "Containerfile"), []byte(containerfile), 0o644); err != nil {
		t.Fatal(err)
	}
	var c config.Config
	c.Org = "organization1"
	c.Project.Containerfile = filepath.Join(repo, "Containerfile")
	return c
}

func TestOrgBaseAndTheImageHash(t *testing.T) {
	user := t.TempDir()
	home := state.Home{User: user, Dir: filepath.Join(user, ".caspian")}

	// A Containerfile that does not start from the base: its context alone.
	plain := projectWithBase(t, "FROM docker.io/library/ubuntu:26.04\n")
	hash, err := InputsHash(context.Background(), plain, home)
	if want, _ := Hash(context.Background(), filepath.Dir(plain.Project.Containerfile)); err != nil || hash != want {
		t.Errorf("without the base: %s %v, want %s", hash, err, want)
	}

	// From the base: Caspian's default, then the org's own, count.
	project := projectWithBase(t, "FROM caspian/1/ubuntu:26.04\nRUN true\n")
	withDefault, err := InputsHash(context.Background(), project, home)
	if err != nil {
		t.Fatal(err)
	}
	contextHash, _ := Hash(context.Background(), filepath.Dir(project.Project.Containerfile))
	if withDefault == contextHash {
		t.Error("the default base counts toward the hash")
	}
	source, err := orgBaseSource(context.Background(), home, "organization1")
	if err != nil || source.own {
		t.Fatalf("no base folder: Caspian's default (%v, %v)", source, err)
	}
	source.cleanup()

	dir := OrgBase(home, "organization1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := orgBaseSource(context.Background(), home, "organization1"); err == nil ||
		!strings.Contains(err.Error(), "has no Containerfile") {
		t.Errorf("a base folder without a Containerfile: %v", err)
	}
	if err := WriteDefaultBase(dir, ""); err != nil {
		t.Fatal(err)
	}
	if same, err := InputsHash(context.Background(), project, home); err != nil || same != withDefault {
		t.Errorf("an unchanged copy of the default builds the same base: %s %v", same, err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "Containerfile"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("RUN apt-get update && apt-get install -y ripgrep\n")
	_ = f.Close()
	changed, err := InputsHash(context.Background(), project, home)
	if err != nil || changed == withDefault {
		t.Errorf("a changed org base changes the image's hash: %s %v", changed, err)
	}
	if source, err := orgBaseSource(context.Background(), home, "organization1"); err != nil || !source.own ||
		source.dir != dir {
		t.Errorf("the org's own base: %+v %v", source, err)
	}
}

func TestToolsArg(t *testing.T) {
	ctx, home := context.Background(), state.Home{Dir: t.TempDir()}
	hash := func(c config.Config) string {
		t.Helper()
		h, err := InputsHash(ctx, c, home)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	without := projectWithBase(t, "FROM docker.io/library/ubuntu:26.04\n")
	before := hash(without)
	without.Tools = []tools.Tool{{Name: "pi"}}
	if arg, err := toolsArg(without); err != nil || arg != "" || hash(without) != before {
		t.Errorf("a Containerfile without the argument gets no tools, and its hash stays: %q %v", arg, err)
	}
	declared := projectWithBase(t, "FROM docker.io/library/ubuntu:26.04\nARG CASPIAN_TOOLS\n"+
		"RUN caspian-guest tools install\n")
	none := hash(declared)
	if arg, err := toolsArg(declared); err != nil || arg != "{}\n" {
		t.Errorf("no tools: the empty mapping, %q %v", arg, err)
	}
	declared.Tools = []tools.Tool{{Name: "claude-code", Version: "2.1.300"}}
	if arg, err := toolsArg(declared); err != nil || arg != tools.Document(declared.Tools) || hash(declared) == none {
		t.Errorf("the tools reach the Containerfile, and count toward its hash: %q %v", arg, err)
	}
	for containerfile, want := range map[string]bool{
		"FROM caspian/1/ubuntu:26.04\nARG CASPIAN_TOOLS\nRUN caspian-guest tools install\n": true,
		"FROM x\n  arg CASPIAN_TOOLS=claude-code\n":                                         true,
		"FROM x\nARG CASPIAN_TOOLS_OTHER\n":                                                 false,
		"FROM x\n# ARG CASPIAN_TOOLS\nRUN echo ARG CASPIAN_TOOLS\n":                         false,
	} {
		if got := declaresArg([]byte(containerfile), "CASPIAN_TOOLS"); got != want {
			t.Errorf("%q: declaresArg = %v, want %v", containerfile, got, want)
		}
	}
}

func TestContextThroughALink(t *testing.T) {
	real := t.TempDir()
	if err := os.WriteFile(filepath.Join(real, "Containerfile"), []byte("FROM x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	viaLink, err := Hash(context.Background(), link)
	direct, _ := Hash(context.Background(), real)
	if err != nil || viaLink != direct {
		t.Errorf("a context through a link is the folder it names: %s %s %v", viaLink, direct, err)
	}
}
