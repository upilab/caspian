//go:build linux

// System test for service policies and response protection through the guest channel.
package test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestTokenSafeServices(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	const canary = "test-canary-kept-on-the-host"
	var upstreamCalls atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		if r.URL.Path != "/allowed" || r.Header.Get("Authorization") != "Bearer "+canary {
			t.Error("upstream received an unexpected request")
		}
		w.Header().Set("X-Echo", canary)
		_, _ = io.WriteString(w, canary)
	}))
	_ = srv.Listener.Close()
	listener, err := net.Listen("tcp", net.JoinHostPort(lanAddress(t), "0"))
	if err != nil {
		t.Fatal(err)
	}
	srv.Listener = listener
	srv.Start()
	defer srv.Close()
	address := listener.Addr().String()
	writeSecrets(t, e, "canary.yaml", map[string]string{"canary": canary})
	addLayer(t, repo, "token-safe", fmt.Sprintf(`services:
  redaction:
    http:
      hosts: ["%[1]s"]
      token: $secret.canary
      allow: ["GET /**"]
      block: ["* /blocked**"]
    env:
      CANARY_PLACEHOLDER: $secret.canary.placeholder
    network:
      allow: ["tcp://%[1]s"]
`, address))
	if _, ok := e.run(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}
	curl := `curl -sS --max-time 10 -i -H "Authorization: Bearer $CANARY_PLACEHOLDER" ` +
		"http://" + address
	if got := e.inVM(t, "main", "bash -lc "+shellQuote(curl+"/blocked")); !strings.Contains(got, "403") {
		t.Error("a request outside the policy did not receive 403")
	}
	got := e.inVM(t, "main", "bash -lc "+shellQuote(curl+"/allowed"))
	if strings.Contains(got, canary) || strings.Count(got, "caspian-placeholder-canary") != 2 {
		t.Error("the upstream header and body were not both redacted in the VM")
	}
	if got := upstreamCalls.Load(); got != 1 {
		t.Errorf("upstream calls: got %d, want 1", got)
	}
}
