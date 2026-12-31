// Merging and exercising the HTTP policies of the built-in modules.
package config

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"caspian/internal/network"
	httpservice "caspian/internal/services/http"
)

func TestServiceRequestPolicyMerges(t *testing.T) {
	opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
services:
  gitlab:
    http:
      allow_clear: true
      allow: ["GET /projects", "POST /test"]
      allow_remove: ["POST /test"]
      block_clear: true
      block: ["* /private", "GET /test"]
instances:
  closed:
    services:
      gitlab:
        http:
          allow_clear: true
          block_remove: ["GET /test"]
  extended:
    services:
      gitlab:
        http:
          allow: []
          block: ["POST /projects"]
`})
	main := loadInstance(t, opts, "main").Config.Services[0]
	sameStrings(t, "main allow", main.Allow, "GET /projects")
	sameStrings(t, "main block", main.Block, "* /private", "GET /test")
	closed := loadInstance(t, opts, "closed").Config.Services[0]
	if closed.Allow == nil || len(closed.Allow) != 0 {
		t.Errorf("cleared policy = %#v, want present empty list", closed.Allow)
	}
	sameStrings(t, "closed block", closed.Block, "* /private")
	extended := loadInstance(t, opts, "extended").Config.Services[0]
	sameStrings(t, "inherited allow", extended.Allow, "GET /projects")
	sameStrings(t, "appended block", extended.Block, "* /private", "GET /test", "POST /projects")
}

func TestServiceRequestPolicyValidation(t *testing.T) {
	for _, tc := range []struct{ policy, problem string }{
		{"", "services.custom.http.allow"},
		{"allow: []", ""},
		{`allow: ["POST no-absolute-path"]`, "services.custom.http.allow"},
		{`allow: ["get /path"]`, "services.custom.http.allow"},
		{"allow: []\n      block: [\"* /tokens?query\"]", "services.custom.http.block"},
	} {
		opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
services:
  custom:
    http:
      hosts: [api.example]
      token: $secret.custom
      ` + tc.policy + "\n"})
		m, err := Load(opts)
		if tc.problem != "" {
			if err == nil || !strings.Contains(err.Error(), tc.problem) {
				t.Errorf("%q: got %v, want error naming %s", tc.policy, err, tc.problem)
			}
		} else if err != nil || m.Config.Services[1].Allow == nil {
			t.Errorf("explicit empty list was not preserved: %v", err)
		}
	}
}

// exerciseModule sends a placeholder through the real proxy to a loopback service. The
// upstream deliberately denies every request so we can distinguish its 403 from Caspian's.
func exerciseModule(t *testing.T, service HTTPService, header string, pass, refuse []string) {
	t.Helper()
	const placeholder = "caspian-placeholder-module"
	const token = "synthetic-module-token"
	var reads, calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if !strings.Contains(r.Header.Get(header), token) {
			t.Error("upstream did not receive the credential")
		}
		http.Error(w, "provider refusal", http.StatusForbidden)
	}))
	defer server.Close()
	host := server.Listener.Addr().String()
	proxy, err := httpservice.New(httpservice.Config{
		Name: service.Name, Hosts: []string{host}, Headers: service.Headers, Placeholder: placeholder,
		Allow: service.Allow, Block: service.Block, Token: func() (string, error) {
			reads.Add(1)
			return token, nil
		},
	}, nil, network.NewLogger(io.Discard))
	if err != nil {
		t.Fatal(err)
	}
	for i, route := range append(pass, refuse...) {
		t.Run(route, func(t *testing.T) {
			reads.Store(0)
			calls.Store(0)
			client, conn := net.Pipe()
			defer func() { _ = client.Close() }()
			_ = client.SetDeadline(time.Now().Add(5 * time.Second))
			go proxy.ServeHTTP(conn)
			if _, err := fmt.Fprintf(client, "%s HTTP/1.1\r\nHost: %s\r\n%s: %s\r\nConnection: close\r\n\r\n",
				route, host, header, placeholder); err != nil {
				t.Fatal(err)
			}
			resp, err := http.ReadResponse(bufio.NewReader(client), nil)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			var want int32
			if i < len(pass) {
				want = 1
			}
			if err != nil || resp.StatusCode != 403 || reads.Load() != want || calls.Load() != want ||
				(strings.TrimSpace(string(body)) == "provider refusal") != (want == 1) {
				t.Errorf("status %d, reads %d, upstream calls %d; want 403/%d/%d, err %v",
					resp.StatusCode, reads.Load(), calls.Load(), want, want, err)
			}
		})
	}
}

func TestGitLabPolicy(t *testing.T) {
	service := loadInstance(t, projectFixture(t, nil), "main").Config.Services[0]
	pass := []string{
		"GET /group/sub/project.git/info/refs?service=git-upload-pack", "POST /group/project.git/git-upload-pack",
		"POST /group/sub/project.git/git-receive-pack", "GET /api/v4/user", "GET /api/v4/projects/1/merge_requests",
		"PUT /api/v4/projects/group%2Fproject/issues/7", "PUT /api/v4/projects/1/merge_requests/3/merge",
		"POST /api/v4/projects/1/merge_requests/3/approve", "POST /api/v4/projects/1/jobs/3/play",
		"POST /api/v4/projects/1/jobs/3/retry", "DELETE /api/v4/projects/1/new_feature/2",
		"POST /api/v4/projects/1/trigger/pipeline",
	}
	refuse := []string{
		"POST /api/v5/project/create/git-upload-pack", "POST /api/graphql", "GET /jwt/auth", "POST /oauth/token",
		"POST /api/v4/personal_access_tokens/self/rotate", "POST /api/v4/user/keys.json", "POST /api/v4/user/keys/",
		"POST /api/v4/user%2Fkeys", "PUT /api/v4/users/123", "POST /api/v4/applications",
		"POST /api/v4/projects/a%2Fb/access_tokens", "POST /api/v4/groups/a%2Fb/deploy_tokens.json",
		"POST /api/v4/projects/42/deploy_keys", "POST /api/v4/projects/1/cluster_agents/2/tokens",
		"POST /api/v4/groups/2/service_accounts/3/personal_access_tokens", "GET /api/v4/projects/42/triggers",
		"GET /api/v4/projects/a%2Fb/triggers/3", "PUT /api/v4/projects/3/triggers/1", "POST /api/v4/projects/3/triggers",
		"POST /api/v4/runners/3/reset_authentication_token", "POST /api/v4/groups/2/runners/reset_registration_token",
	}
	lfs := []string{"POST /org/repo.git/info/lfs/objects/batch", "GET /org/repo.git/info/lfs/locks",
		"POST /org/repo.git/info/lfs/locks", "POST /org/repo.git/info/lfs/locks/verify",
		"POST /org/repo.git/info/lfs/locks/3/unlock"}
	exerciseModule(t, service, "PRIVATE-TOKEN", pass, append(refuse, lfs...))
	t.Run("explicit LFS opt-in", func(t *testing.T) {
		layer := "services:\n  gitlab:\n    from: module.gitlab.api\n    with: {lfs: true}\n"
		opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + layer})
		gitlab := loadInstance(t, opts, "main").Config.Services[0]
		exerciseModule(t, gitlab, "Authorization", append(lfs, pass...), refuse)
	})
}

func TestGitLabLFSLayers(t *testing.T) {
	opts := projectFixture(t, map[string]string{projectFile: testProjectYAML + `
services:
  gitlab:
    with: {lfs: true}
instances:
  offsite:
    services:
      gitlab:
        with: {lfs: false}
  closed:
    services:
      gitlab:
        http: {allow_clear: true}
  limited:
    services:
      gitlab:
        http:
          allow_remove: ["POST /**/*.git/info/lfs/objects/batch"]
`})
	main := loadInstance(t, opts, "main")
	var out strings.Builder
	if err := main.Show(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "(lfs from caspian.yaml)") {
		t.Error("config show did not identify the layer that enabled LFS")
	}
	batch := []string{"POST /org/repo.git/info/lfs/objects/batch"}
	locks := []string{"GET /org/repo.git/info/lfs/locks"}
	for _, name := range []string{"offsite", "closed"} {
		service := loadInstance(t, opts, name).Config.Services[0]
		exerciseModule(t, service, "Authorization", nil, append(batch, locks...))
	}
	limited := loadInstance(t, opts, "limited").Config.Services[0]
	exerciseModule(t, limited, "Authorization", locks, batch)
}

func TestAnthropicPolicies(t *testing.T) {
	apiOnly := []string{
		"POST /v1/messages/batches", "GET /v1/messages/batches?limit=10", "GET /v1/messages/batches/b1",
		"POST /v1/messages/batches/b1/cancel", "DELETE /v1/messages/batches/b1", "GET /v1/messages/batches/b1/results",
		"POST /v1/files", "GET /v1/files", "GET /v1/files/f1", "DELETE /v1/files/f1", "GET /v1/files/f1/content",
		"POST /v1/skills", "GET /v1/skills", "GET /v1/skills/s1", "DELETE /v1/skills/s1",
		"POST /v1/skills/s1/versions", "GET /v1/skills/s1/versions", "GET /v1/skills/s1/versions/1",
		"DELETE /v1/skills/s1/versions/1", "GET /v1/skills/s1/versions/1/content",
	}
	for variant, header := range map[string]string{"api": "x-api-key", "subscription": "Authorization"} {
		t.Run(variant, func(t *testing.T) {
			opts := projectFixture(t, map[string]string{orgFile: "services:\n  model:\n    from: module.anthropic." + variant})
			service := loadInstance(t, opts, "main").Config.Services[0]
			pass := []string{
				"POST /v1/messages?beta=true", "POST /v1/messages/count_tokens", "GET /v1/models", "GET /v1/models/name",
			}
			refuse := []string{
				"POST /v1/oauth/token", "GET /v1/organizations/api_keys", "POST /v1/tunnels/t1/reveal_token",
				"GET /v1/environments/e1/work/poll", "POST /v1/organizations/webhooks/w1/regenerate_signing_secret",
				"POST /v1/messages/batches/b1/results", "GET /v1/files/f1/share", "GET /v1/files/f1%2Fcontent",
				"POST /v1/skills/s1/versions/1/content", "GET /v1/skills/s1/versions/1/other",
			}
			if variant == "api" {
				pass = append(pass, apiOnly...)
			} else {
				refuse = append(refuse, apiOnly...)
			}
			exerciseModule(t, service, header, pass, refuse)
		})
	}
}
