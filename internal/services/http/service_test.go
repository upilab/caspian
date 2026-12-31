// Tests for the http service proxy.
//
// These tests need no VM. They run full round trips from a guest client that trusts only the
// instance authority, through the proxy, to an upstream server.
//
// Key responsibilities:
//
//   - Credentials: the placeholder is replaced as a whole word only, a missing or short
//     placeholder is refused.
//   - Refusals: no token over plain HTTP, no TRACE, and no other host on the same connection.
//   - Rejections: a rejected token gives a clear message, and an unreadable secret a clear 502.
package http

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"caspian/internal/network"
	"caspian/internal/services/authority"
)

// newService returns the service cfg describes, with the placeholder
// caspian-placeholder-<name> and an explicit allow-all policy for tests without rules.
func newService(t *testing.T, cfg Config) *Service {
	t.Helper()
	if cfg.Allow == nil {
		cfg.Allow = []string{"* /**"}
	}
	if cfg.Placeholder == "" {
		cfg.Placeholder = "caspian-placeholder-" + cfg.Name
	}
	auth, err := authority.New(cfg.Hosts)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg, auth, network.NewLogger(io.Discard))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSwapPlaceholder(t *testing.T) {
	s := newService(t, Config{Name: "gitlab", Hosts: []string{"gitlab.example"}, Token: Static("real"),
		Headers: []string{"Authorization", "PRIVATE-TOKEN"}})
	basic := func(text string) string { return "Basic " + base64.StdEncoding.EncodeToString([]byte(text)) }
	cases := []struct {
		header, in, want string
		carries          bool
	}{
		{"Authorization", "Bearer caspian-placeholder-gitlab", "Bearer real", true},
		{"PRIVATE-TOKEN", "caspian-placeholder-gitlab", "real", true},
		// In Basic, the tool's own user name stays; Git sends oauth2.
		{"Authorization", basic("oauth2:caspian-placeholder-gitlab"), basic("oauth2:real"), true},
		{"Authorization", basic("deploy:caspian-placeholder-gitlab"), basic("deploy:real"), true},
		{"Authorization", basic("caspian-placeholder-gitlab:"), basic("real:"), true},
		// Anything else goes out as the guest sent it.
		{"Authorization", basic("dev:fake"), basic("dev:fake"), false},
		{"Authorization", "Bearer another-token", "Bearer another-token", false},
		{"Authorization", "Bearer caspian-placeholder-gitlab-two", "Bearer caspian-placeholder-gitlab-two", false},
		{"X-Other", "caspian-placeholder-gitlab", "caspian-placeholder-gitlab", false},
	}
	for _, c := range cases {
		header := nethttp.Header{}
		header.Set(c.header, c.in)
		if got := s.carriesPlaceholder(header); got != c.carries {
			t.Errorf("%s %q: carries the placeholder %v, want %v", c.header, c.in, got, c.carries)
		}
		s.swapPlaceholder(header, "real")
		if got := header.Get(c.header); got != c.want {
			t.Errorf("%s %q: got %q, want %q", c.header, c.in, got, c.want)
		}
	}
	// A request without a credential gets none.
	header := nethttp.Header{}
	s.swapPlaceholder(header, "real")
	if len(header) != 0 {
		t.Errorf("a request without a credential gets %v", header)
	}
}

func TestRejectsMissingOrShortPlaceholder(t *testing.T) {
	auth, _ := authority.New([]string{"x.example"})
	for _, placeholder := range []string{"", "short"} {
		_, err := New(Config{Name: "x", Hosts: []string{"x.example"}, Token: Static("t"), Placeholder: placeholder},
			auth, network.NewLogger(io.Discard))
		if err == nil {
			t.Errorf("placeholder %q: want an error", placeholder)
		}
	}
}

// roundTrip sends one request from a client that trusts only the instance
// authority, through s.ServeTLS, to the upstream server, and returns the
// response.
func roundTrip(t *testing.T, s *Service, upstream *httptest.Server, req *nethttp.Request) *nethttp.Response {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(upstream.Certificate())
	upstreamAddr := upstream.Listener.Addr().String()
	s.transport = &nethttp.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "example.com"},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, upstreamAddr)
		},
	}
	guest, host := net.Pipe()
	go s.ServeTLS(host)
	guestRoots := x509.NewCertPool()
	guestRoots.AppendCertsFromPEM(s.authority.CertificatePEM())
	tlsConn := tls.Client(guest, &tls.Config{ServerName: "gitlab.example", RootCAs: guestRoots})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatalf("the guest does not accept the authority's certificate: %v", err)
	}
	if err := req.Write(tlsConn); err != nil {
		t.Fatal(err)
	}
	resp, err := nethttp.ReadResponse(bufio.NewReader(tlsConn), req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tlsConn.Close() })
	return resp
}

func TestRoundTripReplacesTheToken(t *testing.T) {
	var seen string
	upstream := httptest.NewTLSServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		seen = r.Header.Get("Authorization")
		_, _ = io.WriteString(w, "hello from upstream")
	}))
	defer upstream.Close()
	s := newService(t, Config{Name: "gitlab", Hosts: []string{"gitlab.example"}, Token: Static("real-token")})
	req, _ := nethttp.NewRequest("GET", "https://gitlab.example/api/v4/user", nil)
	req.Header.Set("Authorization", "Bearer caspian-placeholder-gitlab")
	resp := roundTrip(t, s, upstream, req)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "hello from upstream" {
		t.Fatalf("status %d, body %q", resp.StatusCode, body)
	}
	if seen != "Bearer real-token" {
		t.Fatalf("upstream saw Authorization %q", seen)
	}
}

func TestRoundTripExplainsARejectedToken(t *testing.T) {
	var seen []string
	upstream := httptest.NewTLSServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		w.Header().Set("WWW-Authenticate", `Basic realm="GitLab"`)
		w.WriteHeader(nethttp.StatusUnauthorized)
		_, _ = io.WriteString(w, "from upstream")
	}))
	defer upstream.Close()
	s := newService(t, Config{Name: "gitlab", Hosts: []string{"gitlab.example"}, Token: Static("expired")})

	// Git's first request carries no credential: the server's challenge
	// reaches it, so it asks its credential helper.
	req, _ := nethttp.NewRequest("GET", "https://gitlab.example/group/repo.git/info/refs", nil)
	resp := roundTrip(t, s, upstream, req)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 401 || resp.Header.Get("WWW-Authenticate") == "" || string(body) != "from upstream" {
		t.Errorf("without the placeholder: status %d, challenge %q, body %q", resp.StatusCode,
			resp.Header.Get("WWW-Authenticate"), body)
	}
	// With the placeholder, the real token was rejected: a clear message,
	// and no challenge that would make Git ask for a password.
	req, _ = nethttp.NewRequest("GET", "https://gitlab.example/group/repo.git/info/refs", nil)
	req.SetBasicAuth("oauth2", "caspian-placeholder-gitlab")
	resp = roundTrip(t, s, upstream, req)
	body, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != 401 || resp.Header.Get("WWW-Authenticate") != "" ||
		!bytes.Contains(body, []byte("was rejected")) {
		t.Errorf("with the placeholder: status %d, challenge %q, body %q", resp.StatusCode,
			resp.Header.Get("WWW-Authenticate"), body)
	}
	if len(seen) != 2 || seen[0] != "" || seen[1] != "Basic "+base64.StdEncoding.EncodeToString([]byte("oauth2:expired")) {
		t.Errorf("the server saw Authorization %q: nothing, then the token in place of the placeholder", seen)
	}
}

func TestNeverSendsTheTokenOverPlainHTTP(t *testing.T) {
	s := newService(t, Config{Name: "anthropic", Hosts: []string{"api.anthropic.example", "llm.example:11434"},
		Token: Static("real")})
	for _, c := range []struct {
		host, scheme string
		want         bool
	}{
		{"api.anthropic.example", "https", true},
		{"api.anthropic.example", "http", false},     // an HTTPS host's token never goes out in clear
		{"api.anthropic.example:443", "http", false}, // nor on its HTTPS port
		{"llm.example:11434", "http", true},          // a host with its own port may be plain HTTP
	} {
		if got := s.servesHost(c.host, c.scheme); got != c.want {
			t.Errorf("%s over %s: %v, want %v", c.host, c.scheme, got, c.want)
		}
	}
}

func TestRefusesAnotherHostOnTheConnection(t *testing.T) {
	upstream := httptest.NewTLSServer(nethttp.HandlerFunc(func(nethttp.ResponseWriter, *nethttp.Request) {
		t.Error("the request reached upstream")
	}))
	defer upstream.Close()
	s := newService(t, Config{Name: "gitlab", Hosts: []string{"gitlab.example"}, Token: Static("real")})
	req, _ := nethttp.NewRequest("GET", "https://gitlab.example/", nil)
	req.Host = "evil.example"
	resp := roundTrip(t, s, upstream, req)
	if resp.StatusCode != nethttp.StatusMisdirectedRequest {
		t.Fatalf("status %d, want 421", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "only serves gitlab.example") {
		t.Fatalf("body %q", body)
	}
}

func TestUnreadableSecret(t *testing.T) {
	s := newService(t, Config{Name: "gitlab", Hosts: []string{"gitlab.example"},
		Token: func() (string, error) { return "", errors.New("the file is gone") }})
	request := httptest.NewRequest(nethttp.MethodGet, "https://gitlab.example/api", nil)
	request.Header.Set("Authorization", "Bearer caspian-placeholder-gitlab")
	response := httptest.NewRecorder()
	s.handler("https").ServeHTTP(response, request)
	if response.Code != nethttp.StatusBadGateway || !strings.Contains(response.Body.String(), "could not be read") {
		t.Errorf("an unreadable secret gives a clear 502: %d %q", response.Code, response.Body.String())
	}
	// Over plain HTTP, the request is refused before any token is read.
	request = httptest.NewRequest(nethttp.MethodGet, "http://gitlab.example/api", nil)
	response = httptest.NewRecorder()
	s.handler("http").ServeHTTP(response, request)
	if response.Code != nethttp.StatusForbidden || !strings.Contains(response.Body.String(), "over HTTPS only") {
		t.Errorf("plain HTTP is refused: %d %q", response.Code, response.Body.String())
	}
}

func TestReviewFixesOfTheHandler(t *testing.T) {
	s := newService(t, Config{Name: "anthropic", Hosts: []string{"api.anthropic.example", "llm.example:11434"},
		Token: Static("real")})
	serve := func(scheme, method, host string) int {
		req := httptest.NewRequest(method, scheme+"://"+host+"/", nil)
		req.Host = host
		w := httptest.NewRecorder()
		s.handler(scheme).ServeHTTP(w, req)
		return w.Code
	}
	// TRACE would echo the real token back.
	if code := serve("https", "TRACE", "api.anthropic.example"); code != nethttp.StatusMethodNotAllowed {
		t.Errorf("TRACE: %d", code)
	}
	// Plain HTTP: refused for a host without a port, not for one with its own.
	for _, host := range []string{"api.anthropic.example", "api.anthropic.example:443"} {
		if code := serve("http", "GET", host); code != nethttp.StatusForbidden {
			t.Errorf("plain HTTP to an HTTPS host, %s: %d", host, code)
		}
	}
	if code := serve("http", "GET", "llm.example:11434"); code == nethttp.StatusForbidden {
		t.Error("plain HTTP to a host with its own port is allowed")
	}
}

func TestPlaceholdersMatchAsWholeWords(t *testing.T) {
	r := httptest.NewRequest("GET", "https://git.partner.example/", nil)
	r.Header.Set("PRIVATE-TOKEN", "caspian-placeholder-gitlab-partner")
	if placeholderIn(r, "caspian-placeholder-gitlab") {
		t.Error("gitlab's placeholder is not in gitlab-partner's")
	}
	if !placeholderIn(r, "caspian-placeholder-gitlab-partner") {
		t.Error("gitlab-partner's own placeholder is found")
	}
}
