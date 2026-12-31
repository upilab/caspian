// Request policy tests use only synthetic credentials and local upstreams.
package http

import (
	"bytes"
	"io"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"caspian/internal/network"
)

func TestNewRequiresAllow(t *testing.T) {
	cfg := Config{Name: "test", Hosts: []string{"test.example"}, Token: Static(testCredential),
		Placeholder: "synthetic-placeholder"}
	if _, err := New(cfg, nil, nil); err == nil {
		t.Error("accepted a service without an allow list")
	}
	cfg.Allow = []string{}
	if _, err := New(cfg, nil, nil); err != nil {
		t.Errorf("empty allow list: %v", err)
	}
}

func TestPolicyDecisions(t *testing.T) {
	for _, tc := range []struct {
		name, path, reason string
		allow, block       []string
	}{
		{"wire only", "/projects/g%2Fp/keys", "matched http.block: POST /projects/*/keys**",
			[]string{"* /**"}, []string{"POST /projects/*/keys**"}},
		{"decoded only", "/user%2Fkeys", "matched http.block: * /user/**",
			[]string{"POST /**"}, []string{"* /user/**"}},
		{"different allows", "/a/b%2Fc", "no http.allow rule matches",
			[]string{"POST /a/*", "POST /a/b/c"}, nil},
		{"trailing slash", "/private/", "matched http.block: POST /private",
			[]string{"* /**"}, []string{"POST /private"}},
		{"ambiguous slash", "/private%2f", "ambiguous", []string{"* /**"}, nil},
		{"repeated slash", "/a//b", "ambiguous", []string{"* /**"}, nil},
		{"encoded dots", "/a%2f..%2fb", "ambiguous", []string{"* /**"}, nil},
		{"query override", "/public?_method=DELETE", "ambiguous", []string{"* /**"}, nil},
		{"unmatched", "/private?key=not-for-log", "no http.allow rule matches", []string{"GET /**"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newService(t, Config{Name: "policy", Hosts: []string{"test.example"}, Allow: tc.allow, Block: tc.block,
				Token: func() (string, error) {
					t.Error("read token after denial")
					return testCredential, nil
				}})
			var log bytes.Buffer
			s.log = network.NewLogger(&log)
			s.transport = roundTripper(func(*nethttp.Request) (*nethttp.Response, error) {
				t.Fatal("denied request reached upstream")
				return nil, nil
			})
			r := httptest.NewRequest("POST", "https://test.example"+tc.path, nil)
			r.SetBasicAuth("agent", s.Placeholder())
			w := httptest.NewRecorder()
			s.handler("https").ServeHTTP(w, r)
			if w.Code != 403 || !strings.Contains(log.String(), tc.reason) || strings.Contains(log.String(), "not-for-log") {
				t.Errorf("status %d, want 403 and a safe log naming %q", w.Code, tc.reason)
			}
		})
	}
}

func TestPublicRequestAndRedirect(t *testing.T) {
	reads, calls := 0, 0
	s := newService(t, Config{Name: "test", Hosts: []string{"test.example"}, Allow: []string{"GET /file"},
		Block: []string{"* /private"}, Token: func() (string, error) { reads++; return testCredential, nil }})
	s.transport = roundTripper(func(r *nethttp.Request) (*nethttp.Response, error) {
		calls++
		if r.Host != "test.example" || (r.URL.Path == "/file") != (r.Header.Get("Authorization") == testCredential) {
			t.Error("unexpected destination or credential")
		}
		return &nethttp.Response{Request: r, StatusCode: 302, Body: nethttp.NoBody,
			Header: nethttp.Header{"Location": {"https://other.example/file"}}}, nil
	})
	for _, path := range []string{"/private", "/file?download=true"} {
		r := httptest.NewRequest("GET", "https://test.example"+path, nil)
		if path != "/private" {
			r.Header.Set("Authorization", s.Placeholder())
		}
		w := httptest.NewRecorder()
		s.handler("https").ServeHTTP(w, r)
		if w.Code != 302 || w.Header().Get("Location") != "https://other.example/file" {
			t.Errorf("%s: did not pass through redirect", path)
		}
	}
	if calls != 2 || reads != 1 {
		t.Errorf("upstream calls %d, reads %d; want 2 and 1", calls, reads)
	}
}

// TestStreamingSnapshot holds the response open across a rotation, after the first event.
func TestStreamingSnapshot(t *testing.T) {
	const first = "data: ready\n\n"
	release := make(chan struct{})
	upstream := httptest.NewTLSServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, first)
		_ = nethttp.NewResponseController(w).Flush()
		select {
		case <-release:
			_, _ = io.WriteString(w, r.Header.Get("Authorization"))
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			t.Error("proxy waited for the stream to close")
		}
	}))
	t.Cleanup(upstream.Close)
	token := testCredential
	s := newService(t, Config{Name: "test", Hosts: []string{"gitlab.example"},
		Token: func() (string, error) { return token, nil }})
	r, _ := nethttp.NewRequest("GET", "https://gitlab.example/events", nil)
	r.Header.Set("Authorization", s.Placeholder())
	resp := roundTrip(t, s, upstream, r)
	buf := make([]byte, len(first))
	if _, err := io.ReadFull(resp.Body, buf); err != nil || string(buf) != first {
		t.Fatal("first event missing before EOF")
	}
	token = "rotated-synthetic-token"
	close(release)
	if rest, err := io.ReadAll(resp.Body); err != nil || string(rest) != s.Placeholder() {
		t.Error("the response did not use the request's credential snapshot")
	}
}
