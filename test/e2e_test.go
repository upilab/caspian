//go:build linux

// The first usable Caspian, end to end.
//
// These tests need KVM and the test tokens, and run on the test machine.
//
// Key responsibilities:
//
//   - Image: Claude Code, which caspian-guest installs as the configuration names, starts on a terminal without
//     asking for a login, in its own default permission mode, not bypassPermissions.
//   - Services: module.gitlab.api and module.anthropic.subscription, whose secrets are
//     the test tokens, kept on the host.
//   - Agent: clones this repository and pushes a throwaway branch, which the test checks on GitLab
//     and deletes; Claude Code reads the generated AGENTS.md beside a repository's own
//     CLAUDE.md.
//   - Afterwards: the connection log, recreate, and no real token on the VM's disks.
package test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// project is this repository, which the agent pushes a throwaway branch to.
const project = "https://gitlab.com/api/v4/projects/shapim%2Fcaspian"

// gitlabBranch asks GitLab for a branch, or deletes it. It returns the
// answer's status and, when the answer describes the branch, the author of
// its last commit as "name <email>".
func gitlabBranch(t *testing.T, token, method, branch string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(method, project+"/repository/branches/"+url.PathEscape(branch), nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("PRIVATE-TOKEN", token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	var answer struct {
		Commit struct {
			AuthorName  string `json:"author_name"`
			AuthorEmail string `json:"author_email"`
		} `json:"commit"`
	}
	// A deletion and a missing branch have no commit: the author stays empty.
	_ = json.NewDecoder(response.Body).Decode(&answer)
	return response.StatusCode, answer.Commit.AuthorName + " <" + answer.Commit.AuthorEmail + ">"
}

func TestEndToEnd(t *testing.T) {
	gitlab := testToken(t, "GITLAB_TOKEN")
	claude := testToken(t, "CLAUDE_CODE_OAUTH_TOKEN")
	e := setup(t)
	repo := copyProject(t, e)
	writeSecrets(t, e, "tokens.yaml", map[string]string{"gitlab_token": gitlab, "anthropic_subscription_token": claude})
	// The image installs the configured tools with caspian-guest, as the
	// template does; the configuration uses the two built-in modules that
	// hold the services, and Claude Code's, with its hosts.
	containerfile := filepath.Join(repo, "caspian", "image", "Containerfile")
	data, _ := os.ReadFile(containerfile)
	data = append(data, "ARG CASPIAN_TOOLS\nRUN caspian-guest tools install\n"...)
	if err := os.WriteFile(containerfile, data, 0o644); err != nil {
		t.Fatal(err)
	}
	// The agent's commit has the configuration's author, which every project
	// on this machine takes from host.yaml: nothing sets one in the VM.
	writeHostFile(t, e.home, "8GB", "user:\n  name: Caspian end-to-end test\n  email: caspian@example.invalid\n")
	addLayer(t, repo, "services", "services:\n  gitlab:\n    from: module.gitlab.api\n"+
		"  anthropic:\n    from: module.anthropic.subscription\n  claude-code:\n    from: module.tools.claude-code\n")
	// Only the generated AGENTS.md holds the code word.
	instructions := filepath.Join(repo, "caspian", "AGENTS.md")
	data, _ = os.ReadFile(instructions)
	data = append(data, "\nThe code word of this sandbox is PELICAN-7319.\n"...)
	if err := os.WriteFile(instructions, data, 0o644); err != nil {
		t.Fatal(err)
	}

	if out, ok := e.created(t, "-C", repo, "create", "main"); !ok ||
		!strings.Contains(out, "Started  organization1.project1.") {
		t.Fatal("create main")
	}

	// Claude Code's first start on a terminal, before any other run: thanks to
	// caspian-guest's settings it asks for no login, and draws with the
	// terminal's own colors (basic codes, no 24-bit ones); it keeps its own
	// default permission mode (auto mode in 2.1.332), not bypassPermissions.
	screen, _, _ := e.shell(t, repo, "", "main", "--", "bash", "-lc",
		"cd /work && tmux new-session -d -s first -x 110 -y 32 claude && "+
			"for i in $(seq 60); do sleep 1; tmux capture-pane -p -t first | "+
			"grep -q -E 'trust this folder|Claude Code v|login' && break; done; "+
			"sleep 3; tmux capture-pane -p -e -t first; echo CASPIAN-AFTER-TRUST; "+
			// Trusting the folder, the second choice, leads straight to the
			// prompt.
			"tmux send-keys -t first Down Enter; for i in $(seq 30); do sleep 1; "+
			"tmux capture-pane -p -t first | grep -q -E 'shift.tab to cycle|for shortcuts|bypass permissions' && break; done; "+
			"tmux capture-pane -p -t first; tmux kill-session -t first")
	screen, afterTrust, _ := strings.Cut(screen, "CASPIAN-AFTER-TRUST")
	t.Logf("after trusting /work:\n%s", afterTrust)
	atPrompt := strings.Contains(afterTrust, "shift+tab to cycle") || strings.Contains(afterTrust, "for shortcuts")
	if !atPrompt || strings.Contains(afterTrust, "bypass permissions") {
		t.Error("Claude Code reaches its prompt in its own default permission mode, not bypassPermissions")
	}
	plain := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(screen, "")
	t.Logf("Claude Code's first screen:\n%s", plain)
	started := strings.Contains(plain, "trust this folder") || strings.Contains(plain, "Claude Code v")
	if strings.Contains(strings.ToLower(plain), "login") || !started {
		t.Error("Claude Code starts without asking for a login")
	}
	if strings.Contains(screen, "38;2;") {
		t.Error("Claude Code uses the terminal's own colors (the dark-ansi theme)")
	}

	// The agent pushes a throwaway branch through the GitLab service.
	branch := fmt.Sprintf("test/caspian-e2e-%d", time.Now().Unix())
	t.Cleanup(func() { gitlabBranch(t, gitlab, http.MethodDelete, branch) })
	prompt := fmt.Sprintf("In /work, clone https://gitlab.com/shapim/caspian.git with --depth 1, create the branch %s, "+
		"add a file caspian-e2e.txt that says %q, commit it and push the branch to origin. Use only git. "+
		"Then reply with the single word done.", branch, branch)
	start := time.Now()
	stdout, stderr, code := e.shell(t, repo, "", "main", "--", "bash", "-lc",
		"timeout 600 claude -p "+shellQuote(prompt)+" --allowedTools Bash")
	t.Logf("the agent took %.0f s and answered %q (exit %d) %s", time.Since(start).Seconds(),
		strings.TrimSpace(stdout), code, stderr)
	status, author := gitlabBranch(t, gitlab, http.MethodGet, branch)
	if status != http.StatusOK {
		t.Errorf("the agent's branch %s is not on GitLab (%d)", branch, status)
	} else if author != "Caspian end-to-end test <caspian@example.invalid>" {
		t.Errorf("the agent's commit has the configuration's author: got %q", author)
	}

	// Claude Code reads the generated AGENTS.md even in a repository whose
	// own CLAUDE.md would otherwise hide it.
	stdout, stderr, code = e.shell(t, repo, "", "main", "--", "bash", "-lc",
		"mkdir -p /work/other && cd /work/other && printf '# Other\\n\\nUse tabs.\\n' > CLAUDE.md && "+
			"timeout 300 claude -p "+shellQuote("What is the code word of this sandbox, according to your "+
			"instructions? Reply with the code word only, or NONE."))
	t.Logf("in a repository with its own CLAUDE.md, Claude Code answered %q (exit %d) %s",
		strings.TrimSpace(stdout), code, stderr)
	if !strings.Contains(stdout, "PELICAN-7319") {
		t.Error("Claude Code reads /work/AGENTS.md beside the repository's CLAUDE.md")
	}
	// The control: without Caspian's setting, the repository's CLAUDE.md
	// hides the generated file.
	stdout, _, _ = e.shell(t, repo, "", "main", "--", "bash", "-lc",
		"cd /work/other && mv ~/.claude/settings.json ~/settings.json.away && timeout 300 claude -p "+
			shellQuote("What is the code word of this sandbox, according to your instructions? Reply with the "+
				"code word only, or NONE.")+"; mv ~/settings.json.away ~/.claude/settings.json")
	t.Logf("without the setting, Claude Code answered %q", strings.TrimSpace(stdout))
	if strings.Contains(stdout, "PELICAN-7319") {
		t.Error("without Caspian's setting, the repository's CLAUDE.md hides AGENTS.md; the setting is not what works")
	}

	// The VM only ever saw placeholders.
	env, _, _ := e.shell(t, repo, "", "main", "--", "sh", "-c", "env | grep -E 'GITLAB_TOKEN|CLAUDE_CODE_OAUTH_TOKEN'")
	if strings.Contains(env, gitlab) || strings.Contains(env, claude) || !strings.Contains(env, "caspian-placeholder") {
		t.Error("the VM's environment holds placeholders only")
	}
	out, _ := e.run(t, "-C", repo, "net", "log", "main")
	if !strings.Contains(out, "rule gitlab; POST") || !strings.Contains(out, "rule anthropic; POST") {
		t.Error("net log shows the services' requests")
	}
	// The real token only replaces the placeholder, so no request without it,
	// such as Claude Code's for a public list, is rejected for a token.
	if strings.Contains(out, "rejected the token") {
		t.Errorf("no service request was rejected:\n%s", out)
	}
	// What the agent tried and the features do not allow, for the record.
	out, _ = e.run(t, "-C", repo, "net", "log", "main", "--suggest")
	t.Logf("blocked destinations: %q", strings.TrimSpace(out))

	// recreate keeps /work, where the agent's clone is.
	if _, ok := e.timed(t, "-C", repo, "recreate", "main", "--force"); !ok {
		t.Fatal("recreate main")
	}
	if got := e.inVM(t, "main", "cat /work/caspian/caspian-e2e.txt"); !strings.Contains(got, branch) {
		t.Errorf("the clone survives recreate: %q", got)
	}
	if _, ok := e.timed(t, "-C", repo, "stop", "main"); !ok {
		t.Fatal("stop main")
	}
	if _, ok := e.timed(t, "-C", repo, "start", "main"); !ok {
		t.Fatal("start main")
	}
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Fatal("stop main")
	}
	for _, disk := range []string{"overlay.img", "work.img"} {
		path := filepath.Join(e.home, "state", "caspian", "organization1", "project1", "main", disk)
		for name, token := range map[string]string{"GitLab": gitlab, "Claude": claude} {
			if diskContains(t, path, token) {
				t.Errorf("the real %s token is on %s", name, disk)
			}
		}
	}
}
