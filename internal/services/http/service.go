// Package http is Caspian's proxy for a service's hosts, an entry's http.
//
// The guest's connection to a service host ends here, with a certificate of the instance's
// authority, and the proxy forwards each request over a new TLS connection to the real host.
//
// Key responsibilities:
//
//   - Credentials: replaces the service's placeholder with the real token wherever the guest put
//     it in a credential header, Basic values included, and adds nothing to a request without it.
//   - Refusals: requests for another host on the connection, TRACE, which would echo the token,
//     a token over plain HTTP to a host configured without a port, and another service's
//     placeholder ([RefuseOthers]).
//   - Rejected tokens: a 401 for a request that carried the real token becomes a clear message,
//     without the challenge that would make tools such as Git ask for a password.
//   - Connections: serves one TLS or plain HTTP connection with keep-alive until it closes.
package http

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	nethttp "net/http"
	"net/http/httptrace"
	"net/http/httputil"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"time"

	"crypto/tls"

	"caspian/internal/network"
	"caspian/internal/services/authority"
)

// minPlaceholder is the shortest placeholder accepted, so a placeholder
// cannot turn up in unrelated traffic by chance.
const minPlaceholder = 16

// Config is one entry's http, with the secret already read.
type Config struct {
	Name        string
	Hosts       []string               // host, or host:port when not 443
	Token       func() (string, error) // reads the real credential; never sent to the guest
	Headers     []string               // headers that may carry the placeholder; default Authorization
	Allow       []string               // required; empty denies all injection
	Block       []string               // exclusions take precedence over Allow
	Placeholder string                 // what the guest sees in place of the token: its secret's placeholder
}

// Service proxies the requests for one service's hosts.
type Service struct {
	cfg       Config
	authority *authority.Authority
	log       *network.Logger
	// Guard, if set, may refuse a request before it is forwarded; the
	// network uses it to refuse other services' placeholders.
	Guard     func(*nethttp.Request) error
	transport nethttp.RoundTripper
	allow     []requestRule
	block     []requestRule
}

// New checks cfg, fills in its defaults and returns the service.
func New(cfg Config, auth *authority.Authority, log *network.Logger) (*Service, error) {
	if cfg.Name == "" || len(cfg.Hosts) == 0 || cfg.Token == nil || cfg.Placeholder == "" {
		return nil, fmt.Errorf("service %q needs a name, hosts, a token and a placeholder", cfg.Name)
	}
	if len(cfg.Headers) == 0 {
		cfg.Headers = []string{"Authorization"}
	}
	if len(cfg.Placeholder) < minPlaceholder {
		return nil, fmt.Errorf("service %q: the placeholder needs at least %d characters", cfg.Name, minPlaceholder)
	}
	if cfg.Allow == nil {
		return nil, fmt.Errorf("service %q needs an explicit http.allow list", cfg.Name)
	}
	allow, err := parseRules(cfg.Allow)
	if err != nil {
		return nil, fmt.Errorf("service %q http.allow: %w", cfg.Name, err)
	}
	block, err := parseRules(cfg.Block)
	if err != nil {
		return nil, fmt.Errorf("service %q http.block: %w", cfg.Name, err)
	}
	transport := nethttp.DefaultTransport.(*nethttp.Transport).Clone()
	return &Service{cfg: cfg, authority: auth, log: log, transport: transport, allow: allow, block: block}, nil
}

// Name returns the service's name.
func (s *Service) Name() string { return s.cfg.Name }

// Placeholder returns what the guest sees in place of the token.
func (s *Service) Placeholder() string { return s.cfg.Placeholder }

// Hosts returns the service's hosts as configured.
func (s *Service) Hosts() []string { return s.cfg.Hosts }

// ServeTLS serves a connection whose first bytes are a TLS ClientHello for
// one of the service's hosts.
func (s *Service) ServeTLS(conn net.Conn) {
	tlsConn := tls.Server(conn, &tls.Config{GetCertificate: s.authority.Certificate,
		NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12})
	s.serve(tlsConn, "https")
}

// ServeHTTP serves a plain HTTP connection, for a local server without TLS.
func (s *Service) ServeHTTP(conn net.Conn) {
	s.serve(conn, "http")
}

// serve runs an HTTP server on one connection until it closes.
func (s *Service) serve(conn net.Conn, scheme string) {
	server := &nethttp.Server{Handler: s.handler(scheme), ReadHeaderTimeout: 30 * time.Second,
		ErrorLog: nil}
	_ = server.Serve(newOneConnListener(conn))
}

// handler checks each request and forwards it with the real credential.
func (s *Service) handler(scheme string) nethttp.Handler {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme = scheme
			r.Out.URL.Host = r.In.Host
			r.Out.Host = r.In.Host
			if t := tokenFrom(r.In); t != nil {
				t.inserted = s.swapPlaceholder(r.Out.Header, t.value)
				// Use identity explicitly so Go does not request gzip automatically.
				r.Out.Header.Set("Accept-Encoding", "identity")
			}
		},
		Transport:      roundTripper(s.roundTrip),
		ModifyResponse: s.protectResponse,
		ErrorLog:       log.New(io.Discard, "", 0), // upstream error text may carry a credential
		ErrorHandler: func(w nethttp.ResponseWriter, r *nethttp.Request, _ error) {
			s.log.Log(network.Event{Kind: "service", Decision: "failed", Name: r.Host, Rule: s.cfg.Name,
				Reason: "upstream request or response could not be served"})
			nethttp.Error(w, "Caspian: upstream request or response could not be served", nethttp.StatusBadGateway)
		},
	}
	return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		// TRACE echoes the request back, the real token included.
		if r.Method == nethttp.MethodTrace || r.Method == "TRACK" {
			s.log.Log(network.Event{Kind: "service", Decision: "blocked", Name: r.Host, Rule: s.cfg.Name,
				Reason: r.Method + " would echo the token back"})
			nethttp.Error(w, "Caspian: "+r.Method+" is not passed on to a service", nethttp.StatusMethodNotAllowed)
			return
		}
		if scheme == "http" && s.httpsOnly(r.Host) {
			s.log.Log(network.Event{Kind: "service", Decision: "blocked", Name: r.Host, Rule: s.cfg.Name,
				Reason: "plain HTTP to an HTTPS service host: the token is never sent in clear"})
			nethttp.Error(w, "Caspian: "+r.Host+" gets its token over HTTPS only; use https://",
				nethttp.StatusForbidden)
			return
		}
		if !s.servesHost(r.Host, scheme) {
			s.log.Log(network.Event{Kind: "service", Decision: "blocked", Name: r.Host, Rule: s.cfg.Name,
				Reason: "the Host header does not name this service's host"})
			nethttp.Error(w, "Caspian: this connection only serves "+strings.Join(s.cfg.Hosts, ", "),
				nethttp.StatusMisdirectedRequest)
			return
		}
		if s.Guard != nil {
			if err := s.Guard(r); err != nil {
				s.log.Log(network.Event{Kind: "service", Decision: "blocked", Name: r.Host, Rule: s.cfg.Name,
					Reason: err.Error()})
				nethttp.Error(w, "Caspian: "+err.Error(), nethttp.StatusForbidden)
				return
			}
		}
		// A request without the placeholder goes out as the guest sent it:
		// the real token only ever takes the placeholder's place.
		reason := r.Method + " " + r.URL.Path
		if s.carriesPlaceholder(r.Header) {
			if denial := s.refusal(r); denial != "" {
				s.log.Log(network.Event{Kind: "service", Decision: "blocked", Name: r.Host, Rule: s.cfg.Name,
					Reason: denial})
				nethttp.Error(w, "Caspian: this request cannot carry the service token", nethttp.StatusForbidden)
				return
			}
			// Read after the policy check, so blocked requests cannot use or refresh a token.
			value, err := s.cfg.Token()
			if err != nil || len(value) == 0 || len(value) > scanChunk {
				s.log.Log(network.Event{Kind: "service", Decision: "failed", Name: r.Host, Rule: s.cfg.Name,
					Reason: "the secret could not be read"})
				nethttp.Error(w, fmt.Sprintf("Caspian: the secret of service %q could not be read on the host; "+
					"ask the developer to check it", s.cfg.Name), nethttp.StatusBadGateway)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), tokenKey{}, &requestToken{value: value}))
		} else {
			reason += " (without the placeholder: sent as it is)"
		}
		s.log.Log(network.Event{Kind: "service", Decision: "allowed", Name: r.Host, Rule: s.cfg.Name,
			Reason: reason})
		proxy.ServeHTTP(w, r)
	})
}

// servesHost reports whether a request's Host header names one of the
// service's hosts (with the scheme's default port when it has none). Over
// plain HTTP, only a host configured with its own port matches.
func (s *Service) servesHost(host, scheme string) bool {
	host = strings.ToLower(host)
	defaultPort := "443"
	if scheme == "http" {
		defaultPort = "80"
	}
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(host, defaultPort)
	}
	for _, h := range s.cfg.Hosts {
		h = strings.ToLower(h)
		if _, _, err := net.SplitHostPort(h); err != nil {
			// A host without a port is an HTTPS host: its token never goes
			// out over plain HTTP, where anyone on the way could read it.
			if scheme == "http" {
				continue
			}
			h = net.JoinHostPort(h, defaultPort)
		}
		if h == host {
			return true
		}
	}
	return false
}

// carriesPlaceholder reports whether one of the service's credential headers
// holds the placeholder.
func (s *Service) carriesPlaceholder(header nethttp.Header) bool {
	for _, name := range s.cfg.Headers {
		for _, value := range header.Values(name) {
			if _, found := s.swapIn(value, ""); found {
				return true
			}
		}
	}
	return false
}

// swapPlaceholder replaces the placeholder and records the exact header values it inserted.
func (s *Service) swapPlaceholder(header nethttp.Header, token string) []string {
	var inserted []string
	for _, name := range s.cfg.Headers {
		values := header[nethttp.CanonicalHeaderKey(name)]
		for i, value := range values {
			if swapped, found := s.swapIn(value, token); found {
				values[i] = swapped
				inserted = append(inserted, swapped)
				if scheme, encoded, ok := strings.Cut(swapped, " "); ok && strings.EqualFold(scheme, "Basic") {
					inserted = append(inserted, encoded)
				}
			}
		}
	}
	return inserted
}

// swapIn returns a credential header's value with the placeholder replaced
// by token, and whether it held the placeholder. In a Basic value, the
// placeholder is replaced inside the decoded user name and password, so the
// tool's own user name stays; any other value is searched as it is.
func (s *Service) swapIn(value, token string) (string, bool) {
	scheme, encoded, hasScheme := strings.Cut(value, " ")
	if hasScheme && strings.EqualFold(scheme, "Basic") {
		if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded)); err == nil {
			if swapped, found := network.ReplaceToken(string(decoded), s.cfg.Placeholder, token); found {
				return scheme + " " + base64.StdEncoding.EncodeToString([]byte(swapped)), true
			}
		}
	}
	return network.ReplaceToken(value, s.cfg.Placeholder, token)
}

// requestToken is the snapshot of one credential-bearing request.
type requestToken struct {
	value    string
	inserted []string
	redact   redactor
}

// tokenKey keys the token in the request's context.
type tokenKey struct{}

// tokenFrom returns the credential snapshot, or nil for requests without the placeholder.
func tokenFrom(r *nethttp.Request) *requestToken {
	t, _ := r.Context().Value(tokenKey{}).(*requestToken)
	return t
}

// roundTripper adapts roundTrip to the standard HTTP transport interface.
type roundTripper func(*nethttp.Request) (*nethttp.Response, error)

// RoundTrip implements the HTTP transport interface.
func (f roundTripper) RoundTrip(r *nethttp.Request) (*nethttp.Response, error) { return f(r) }

// roundTrip prepares redaction before any credential can go upstream. The standard proxy
// forwards informational headers before ModifyResponse; scrub them before its trace sees them.
func (s *Service) roundTrip(r *nethttp.Request) (*nethttp.Response, error) {
	if t := tokenFrom(r); t != nil {
		redact, err := newRedactor(t.value, t.inserted, s.cfg.Placeholder)
		if err != nil {
			return nil, err
		}
		// All copies of the redactor share one event, even across informational headers and body reads.
		var once sync.Once
		host := r.Host
		redact.onMatch = func(section string) {
			once.Do(func() {
				s.log.Log(network.Event{Kind: "service", Decision: "redacted", Name: host, Rule: s.cfg.Name,
					Reason: "credential found in response " + section})
			})
		}
		t.redact = redact
		trace := &httptrace.ClientTrace{Got1xxResponse: func(_ int, h textproto.MIMEHeader) error {
			redact.header(nethttp.Header(h), "headers")
			return nil
		}}
		r = r.WithContext(httptrace.WithClientTrace(r.Context(), trace))
	}
	return s.transport.RoundTrip(r)
}

// protectResponse scrubs normal responses, keeping the exact credential used for this request.
func (s *Service) protectResponse(resp *nethttp.Response) error {
	t := tokenFrom(resp.Request)
	if t == nil {
		return nil
	}
	if resp.StatusCode == nethttp.StatusUnauthorized {
		s.explainRejection(resp)
		return nil
	}
	if resp.StatusCode == nethttp.StatusSwitchingProtocols || !identityResponse(resp.Header) {
		return errors.New("upstream response cannot be checked for credentials")
	}
	t.redact.header(resp.Header, "headers")
	t.redact.header(resp.Trailer, "trailers")
	if resp.Body != nil && resp.Body != nethttp.NoBody {
		resp.Body = &redactedBody{ReadCloser: resp.Body, redact: t.redact, trailer: resp.Trailer}
		resp.ContentLength = -1
		resp.Header.Del("Content-Length")
		// Redaction can change the bytes, invalidating upstream validators and digests.
		for _, key := range []string{"ETag", "Content-MD5", "Digest", "Content-Digest", "Repr-Digest"} {
			resp.Header.Del(key)
		}
	}
	return nil
}

// Static returns a token that never changes, for tests.
func Static(token string) func() (string, error) {
	return func() (string, error) { return token, nil }
}

// explainRejection turns a 401 for a request that carried the placeholder,
// so the real token, into a clear message, and drops its challenge so tools
// such as Git do not ask for a password. A 401 for a request without the
// placeholder passes as it is: with its challenge, Git then asks its
// credential helper, which gives it the placeholder.
func (s *Service) explainRejection(resp *nethttp.Response) {
	s.log.Log(network.Event{Kind: "service", Decision: "failed", Name: resp.Request.Host, Rule: s.cfg.Name,
		Reason: "the server rejected the token: " + resp.Request.Method + " " + resp.Request.URL.Path})
	message := fmt.Sprintf("Caspian: the token for %s was rejected; it may have expired, or been stored "+
		"incompletely. Ask the developer to replace the secret of service %q.\n", resp.Request.Host, s.cfg.Name)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader([]byte(message)))
	resp.ContentLength = int64(len(message))
	resp.Header = nethttp.Header{"Content-Type": {"text/plain; charset=utf-8"},
		"Content-Length": {strconv.Itoa(len(message))}}
	resp.Trailer = nil
}

// oneConnListener is a net.Listener that hands out a single connection and
// then waits until that connection is closed, so an http.Server serves it
// with keep-alive and stops when it ends.
type oneConnListener struct {
	conn   net.Conn
	once   sync.Once
	closed chan struct{}
	served bool
	mu     sync.Mutex
}

// newOneConnListener wraps conn.
func newOneConnListener(conn net.Conn) *oneConnListener {
	l := &oneConnListener{closed: make(chan struct{})}
	l.conn = &notifyCloseConn{Conn: conn, onClose: func() { l.once.Do(func() { close(l.closed) }) }}
	return l
}

// Accept returns the connection once, then blocks until it is closed.
func (l *oneConnListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	if !l.served {
		l.served = true
		l.mu.Unlock()
		return l.conn, nil
	}
	l.mu.Unlock()
	<-l.closed
	return nil, net.ErrClosed
}

// Close stops the listener; the connection closes on its own.
func (l *oneConnListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

// Addr returns the connection's local address.
func (l *oneConnListener) Addr() net.Addr { return l.conn.LocalAddr() }

// notifyCloseConn calls onClose when the connection is closed.
type notifyCloseConn struct {
	net.Conn
	onClose func()
}

// Close closes the connection and reports it.
func (c *notifyCloseConn) Close() error {
	err := c.Conn.Close()
	c.onClose()
	return err
}

// RefuseOthers makes each service refuse requests that carry another
// service's placeholder in their URL or headers: the agent is sending a
// credential where it does not belong.
func RefuseOthers(all []*Service) {
	for _, s := range all {
		s.Guard = func(r *nethttp.Request) error {
			for _, other := range all {
				if other == s {
					continue
				}
				if placeholderIn(r, other.Placeholder()) {
					return fmt.Errorf("the placeholder of service %s was sent to %s", other.Name(), r.Host)
				}
			}
			return nil
		}
	}
}

// placeholderIn reports whether a request's URL or headers contain p.
func placeholderIn(r *nethttp.Request, p string) bool {
	// As a whole word: one placeholder may hold another's name.
	if network.ContainsToken(r.URL.String(), p) {
		return true
	}
	for _, values := range r.Header {
		for _, v := range values {
			if network.ContainsToken(v, p) {
				return true
			}
		}
	}
	return false
}

// httpsOnly reports whether a plain HTTP request's host is one of the
// service's hosts configured without a port, on port 80 or 443: they get
// their token over HTTPS only. A host configured with its own port, such as
// a local model server, may be plain HTTP.
func (s *Service) httpsOnly(host string) bool {
	name, port, err := net.SplitHostPort(strings.ToLower(host))
	if err != nil {
		name, port = strings.ToLower(host), "80"
	}
	if port != "80" && port != "443" {
		return false
	}
	for _, h := range s.cfg.Hosts {
		if _, _, err := net.SplitHostPort(h); err != nil && strings.ToLower(h) == name {
			return true
		}
	}
	return false
}
