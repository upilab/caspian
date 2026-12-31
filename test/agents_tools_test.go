//go:build linux

// System test that Codex, OpenCode and pi read the generated AGENTS.md.
//
// These tests need KVM and run on the test machine. Each tool is asked, through OpenRouter, for a
// code word that only /work/AGENTS.md holds, starting in /work as interactive logins do. The image
// starts from caspian/1/ubuntu:26.04 and installs the configured tools with caspian-guest; the
// OpenRouter key stays on the host, behind a service.
package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// toolModel is the OpenRouter model the tools use: small and cheap.
const toolModel = "anthropic/claude-haiku-5.5"

func TestOtherAgentsReadInstructions(t *testing.T) {
	openrouter := testToken(t, "OPENROUTER_API_KEY")
	e := setup(t)
	repo := copyProject(t, e)
	writeSecrets(t, e, "openrouter.yaml", map[string]string{"openrouter_token": openrouter})
	containerfile := "FROM caspian/1/ubuntu:26.04\nARG CASPIAN_TOOLS\nRUN caspian-guest tools install\n"
	path := filepath.Join(repo, "caspian", "image", "Containerfile")
	if err := os.WriteFile(path, []byte(containerfile), 0o644); err != nil {
		t.Fatal(err)
	}
	addLayer(t, repo, "tools", `services:
  tools:
    tools:
      codex: true
      opencode: true
      pi: true
    network:
      allow: [models.dev]   # OpenCode's catalog of models

  openrouter:
    http:
      hosts: [openrouter.ai]
      token: $secret.openrouter_token
      allow: ["* /api/v1/**"]
      headers: [Authorization, x-api-key]   # pi sends Anthropic models' key as x-api-key
    network:
      allow: [openrouter.ai]
    env:
      OPENROUTER_API_KEY: $secret.openrouter_token.placeholder
`)
	instructions := filepath.Join(repo, "caspian", "AGENTS.md")
	data, _ := os.ReadFile(instructions)
	data = append(data, "\nThe code word of this sandbox is HERON-4482.\n"...)
	if err := os.WriteFile(instructions, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}

	// Each tool starts in /work, as interactive logins do, where /work/AGENTS.md lives.
	prompt := shellQuote("What is the code word of this sandbox, according to your instructions? " +
		"Reply with the code word only, or NONE.")
	codexProvider := shellQuote(`model_providers.openrouter={name="OpenRouter",` +
		`base_url="https://openrouter.ai/api/v1",env_key="OPENROUTER_API_KEY"}`)
	for tool, command := range map[string]string{
		"opencode": "opencode run --model openrouter/" + toolModel + " " + prompt,
		"pi":       "pi --provider openrouter --model " + toolModel + " -p " + prompt,
		"codex": "codex exec --skip-git-repo-check -c model_provider=openrouter -c " + codexProvider +
			" -m " + toolModel + " " + prompt,
	} {
		stdout, stderr, code := e.shell(t, repo, "", "main", "--", "bash", "-lc",
			"cd /work && timeout 300 "+command+" </dev/null")
		t.Logf("%s answered %q (exit %d); stderr: %s", tool, strings.TrimSpace(stdout), code, lastLines(stderr, 5))
		if !strings.Contains(stdout, "HERON-4482") {
			t.Errorf("%s does not read the generated AGENTS.md", tool)
		}
	}
	log, _ := e.run(t, "-C", repo, "net", "log", "main")
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "openrouter") && !strings.Contains(line, "allowed") {
			t.Logf("net log: %s", line)
		}
	}
	out, _ := e.run(t, "-C", repo, "net", "log", "main", "--suggest")
	t.Logf("blocked destinations: %q", strings.TrimSpace(out))
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Error("stop main")
	}
}
