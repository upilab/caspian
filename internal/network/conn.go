// Handling the connections the guest forwards.
//
// Each connection is decided by name and address, opened from the host, and its data is copied
// both ways; a connection to a service's host is handed to that service's proxy.
//
// Key responsibilities:
//
//   - Decision: the name the client asks for (TLS or HTTP), checked against the name the guest
//     resolved for the address, then the allow rules; every decision is logged.
//   - Plain HTTP: each request on the connection must name the allowed host and carry no
//     service's placeholder.
//   - Placeholders: [ContainsToken] and [ReplaceToken] find and replace a placeholder as a whole
//     word only.
//   - DNS: answers the guest stub's framed queries, also those a program sent over TCP.
//   - Copying: data both ways with half-closes, and a deadline once one side has finished.

package network

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"caspian/internal/protocol"
)

// Service is a service proxy that takes over the connections to its hosts;
// internal/services implements it.
type Service interface {
	// ServeTLS serves a connection whose first bytes are a TLS ClientHello.
	ServeTLS(conn net.Conn)
	// ServeHTTP serves a plain HTTP connection.
	ServeHTTP(conn net.Conn)
	// Placeholder is the value the guest sees in place of this service's secret.
	Placeholder() string
}

// ServiceKey is the key of Handler.Services for a host name and port:
// "name" for port 443, "name:port" otherwise.
func ServiceKey(name string, port uint16) string {
	name = normalizeName(name)
	if port == 443 {
		return name
	}
	return net.JoinHostPort(name, strconv.Itoa(int(port)))
}

// Handler serves the connections and DNS queries of one instance.
type Handler struct {
	Rules []Rule
	Names *NameTable
	DNS   *DNS
	Log   *Logger
	// Services maps ServiceKey(host, port) to the service of that host.
	Services map[string]Service
	// SniffWait is how long a connection may stay silent before it is
	// decided without a TLS or HTTP name (server-first protocols). Ports 80
	// and 443 wait webSniffWait instead.
	SniffWait time.Duration
	// Dial opens connections from the host; net.Dialer.DialContext by default.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
	// Sent and Received count the bytes of the guest's connections, for
	// `caspian status <name>`.
	Sent, Received atomic.Int64
}

// countingConn counts the bytes a guest connection carries.
type countingConn struct {
	net.Conn
	h *Handler
}

// Read counts what the guest sends.
func (c countingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.h.Sent.Add(int64(n))
	return n, err
}

// Write counts what the guest receives.
func (c countingConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.h.Received.Add(int64(n))
	return n, err
}

// CloseWrite ends the sending half, when the connection supports it.
func (c countingConn) CloseWrite() error {
	if half, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return half.CloseWrite()
	}
	return nil
}

// decision is the outcome for one connection.
type decision struct {
	allowed bool
	name    string
	source  string
	rule    string
	reason  string
}

// decide applies the allow rules to a connection to dst whose client asked
// for sniffed (a TLS or HTTP name, or empty).
//
//   - "*" or an address rule decides by address alone.
//   - A client that names its server (TLS or HTTP) is judged by that name,
//     and the address must be one the guest resolved for it; this stops a
//     client from sending an allowed name to any address, and an allowed
//     address shared by a CDN from serving names that are not allowed.
//   - Otherwise the names the guest resolved to the address decide.
func (h *Handler) decide(dst netip.AddrPort, sniffed, source string) decision {
	addr, port := dst.Addr(), dst.Port()
	if rule, ok := matchAddress(h.Rules, addr, port); ok {
		return decision{allowed: true, name: sniffed, source: source, rule: rule.Text}
	}
	if sniffed == "" && (source == "tls" || port == 80 || port == 443) {
		// A client of the web ports names its server, in the TLS greeting or
		// the HTTP Host header. One that does not, or hides it (a greeting
		// split across records, an unknown method), could reach any site
		// sharing an allowed host's CDN address: only address rules allow it.
		return decision{source: source, reason: "no server name in the TLS greeting or the HTTP request"}
	}
	if sniffed != "" {
		rule, ok := matchName(h.Rules, sniffed, port)
		switch {
		case !ok:
			return decision{name: sniffed, source: source, reason: "no allow rule for this name and port"}
		case !h.Names.Resolved(sniffed, addr):
			return decision{name: sniffed, source: source, reason: "the guest did not resolve this name to this address"}
		default:
			return decision{allowed: true, name: sniffed, source: source, rule: rule.Text}
		}
	}
	names := h.Names.Names(addr)
	for _, name := range names {
		if rule, ok := matchName(h.Rules, name, port); ok {
			return decision{allowed: true, name: name, source: "dns", rule: rule.Text}
		}
	}
	reason := "no allow rule for the names resolved to this address on this port"
	if len(names) == 0 {
		reason = "no allow rule for this address and port"
	}
	if hasAll(h.Rules) && (!isPublic(addr) || onHostNetwork(addr)) {
		reason = "\"*\" covers only the public internet, not local networks or this machine; a rule must name " +
			"this address or its name"
	}
	if len(names) == 0 {
		return decision{reason: reason}
	}
	return decision{name: names[0], source: "dns", reason: reason}
}

// webSniffWait is how long a connection to port 80 or 443 may stay silent
// before its first bytes arrive. On those ports the client always speaks
// first, but tools may open a connection early and send their request later.
const webSniffWait = 10 * time.Second

// sniffWait returns how long to wait for a connection's first bytes.
func (h *Handler) sniffWait(port uint16) time.Duration {
	if port == 80 || port == 443 {
		return webSniffWait
	}
	return h.SniffWait
}

// ServeTCP handles one forwarded connection: the header with the original
// destination, then the client's data.
func (h *Handler) ServeTCP(guest net.Conn) {
	defer func() { _ = guest.Close() }()
	conn := countingConn{Conn: guest, h: h}
	br := bufio.NewReaderSize(conn, maxSniff+5)
	dst, err := protocol.ReadTCPHeader(br)
	if err != nil {
		h.Log.Log(Event{Kind: "connection", Decision: "failed", Reason: "bad header: " + err.Error()})
		return
	}
	if dst.Port() == 53 {
		h.serveDNSOverTCP(conn, br)
		return
	}
	name, source := sniffName(conn, br, h.sniffWait(dst.Port()))
	if name == "" && br.Buffered() == 0 && (dst.Port() == 80 || dst.Port() == 443) {
		// On the web ports the client speaks first. One that sent nothing
		// closed the connection at once, as clients do when they try several
		// addresses, or opened it early and never used it: nothing to decide.
		h.Log.Log(Event{Kind: "connection", Decision: "closed", Address: dst.Addr().String(), Port: dst.Port(),
			Reason: "the client sent nothing"})
		return
	}
	if service, ok := h.Services[ServiceKey(name, dst.Port())]; ok && name != "" {
		// A service's host needs an allow rule, as any destination does:
		// the proxy adds the token, and the rules decide where the VM
		// connects.
		event := Event{Kind: "connection", Name: name, Source: source, Address: dst.Addr().String(),
			Port: dst.Port()}
		rule, allowed := matchName(h.Rules, name, dst.Port())
		if !allowed {
			rule, allowed = matchAddress(h.Rules, dst.Addr(), dst.Port())
		}
		if !allowed {
			event.Decision, event.Reason = "blocked", "a service's host, but no allow rule for this name and port"
			h.Log.Log(event)
			return
		}
		event.Decision, event.Rule, event.Reason = "allowed", rule.Text, "service host"
		h.Log.Log(event)
		if source == "tls" {
			service.ServeTLS(readerConn{conn, br})
		} else {
			service.ServeHTTP(readerConn{conn, br})
		}
		return
	}
	if source == "http" {
		if leaked := h.placeholderIn(br); leaked != "" {
			h.Log.Log(Event{Kind: "connection", Decision: "blocked", Name: name, Source: source,
				Address: dst.Addr().String(), Port: dst.Port(),
				Reason: "the placeholder of service " + leaked + " was sent to another host"})
			return
		}
	}
	d := h.decide(dst, name, source)
	event := Event{Kind: "connection", Name: d.name, Source: d.source, Address: dst.Addr().String(),
		Port: dst.Port(), Rule: d.rule, Reason: d.reason}
	if !d.allowed {
		event.Decision = "blocked"
		h.Log.Log(event)
		return
	}
	dial := h.Dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	}
	upstream, err := dial(context.Background(), "tcp", dst.String())
	if err != nil {
		event.Decision, event.Reason = "failed", err.Error()
		h.Log.Log(event)
		return
	}
	defer func() { _ = upstream.Close() }()
	event.Decision = "allowed"
	h.Log.Log(event)
	if d.source == "http" && d.name != "" {
		h.pipeHTTP(conn, br, upstream, event)
		return
	}
	pipe(readerConn{conn, br}, upstream)
}

// pipeHTTP passes a plain HTTP connection on request by request: each one
// must name the host the connection was allowed for and carry no service's
// placeholder. Otherwise a later request on the same connection could reach
// another site that shares the allowed one's address, as CDNs do; the first
// request alone decided before. An upgrade (WebSocket) over plain HTTP ends
// the checks, so it is not passed on.
func (h *Handler) pipeHTTP(guest net.Conn, br *bufio.Reader, upstream net.Conn, event Event) {
	responses := make(chan struct{})
	go func() {
		_, _ = io.Copy(guest, upstream)
		closeWrite(guest)
		close(responses)
	}()
	for {
		req, err := http.ReadRequest(br)
		if err != nil {
			break
		}
		host := strings.ToLower(req.Host)
		if withoutPort, _, err := net.SplitHostPort(host); err == nil {
			host = withoutPort
		}
		reason := ""
		switch {
		case normalizeName(host) != normalizeName(event.Name):
			reason = "a later request on the connection named " + host
		case req.Header.Get("Upgrade") != "":
			reason = "an upgrade of a plain HTTP connection is not passed on"
		case h.placeholderInRequest(req) != "":
			reason = "the placeholder of service " + h.placeholderInRequest(req) + " was sent to another host"
		}
		if reason != "" {
			blocked := event
			blocked.Decision, blocked.Reason = "blocked", reason
			h.Log.Log(blocked)
			_ = req.Body.Close()
			_ = upstream.Close()
			_ = guest.Close()
			<-responses
			return
		}
		// The request goes on as it came; Go adds no User-Agent of its own.
		if _, ok := req.Header["User-Agent"]; !ok {
			req.Header["User-Agent"] = []string{""}
		}
		err = req.Write(upstream)
		_ = req.Body.Close()
		if err != nil {
			break
		}
	}
	closeWrite(upstream)
	idleAfterClose(guest, upstream)
	<-responses
}

// placeholderInRequest returns the name of the service whose placeholder
// appears in a plain HTTP request's target or headers, or "".
func (h *Handler) placeholderInRequest(req *http.Request) string {
	var b strings.Builder
	b.WriteString(req.RequestURI)
	for k, values := range req.Header {
		b.WriteString("\n" + k + ": " + strings.Join(values, ", "))
	}
	text := b.String()
	for key, service := range h.Services {
		if p := service.Placeholder(); p != "" && ContainsToken(text, p) {
			return key
		}
	}
	return ""
}

// ContainsToken reports whether s holds token as a whole word: not as part
// of a longer token, such as one service's placeholder inside another's.
func ContainsToken(s, token string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], token)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(token)
		if (start == 0 || !tokenByte(s[start-1])) && (end == len(s) || !tokenByte(s[end])) {
			return true
		}
		i = start + 1
	}
}

// ReplaceToken replaces each whole-word occurrence of token in s (see
// ContainsToken) with replacement, and reports whether there was one.
func ReplaceToken(s, token, replacement string) (string, bool) {
	var out strings.Builder
	found := false
	for i := 0; ; {
		j := strings.Index(s[i:], token)
		if j < 0 {
			out.WriteString(s[i:])
			return out.String(), found
		}
		start, end := i+j, i+j+len(token)
		if (start == 0 || !tokenByte(s[start-1])) && (end == len(s) || !tokenByte(s[end])) {
			out.WriteString(s[i:start])
			out.WriteString(replacement)
			found = true
			i = end
			continue
		}
		out.WriteString(s[i : start+1])
		i = start + 1
	}
}

// tokenByte reports whether c can be part of a placeholder.
func tokenByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.'
}

// placeholderIn returns the name of the service whose placeholder appears in
// the buffered start of a plain HTTP connection, or an empty string.
func (h *Handler) placeholderIn(br *bufio.Reader) string {
	start, _ := br.Peek(br.Buffered())
	for key, service := range h.Services {
		if p := service.Placeholder(); p != "" && ContainsToken(string(start), p) {
			return key
		}
	}
	return ""
}

// serveDNSOverTCP answers DNS queries a guest program sent over TCP.
func (h *Handler) serveDNSOverTCP(conn net.Conn, r io.Reader) {
	for {
		query, err := protocol.ReadDNSMessage(r)
		if err != nil {
			return
		}
		response, err := h.DNS.Answer(query)
		if err != nil || protocol.WriteDNSMessage(conn, response) != nil {
			return
		}
	}
}

// ServeDNS handles one vsock connection of the guest's DNS stub, which sends
// one or more framed queries.
func (h *Handler) ServeDNS(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	h.serveDNSOverTCP(conn, conn)
}

// readerConn reads through a buffered reader that already holds the start of
// the connection, and writes and closes the connection itself.
type readerConn struct {
	net.Conn
	r io.Reader
}

func (c readerConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// pipe copies data both ways until both directions end, passing on each
// end-of-stream as a half-close, as protocols like HTTP/1.0 need. Once one
// direction has ended, the other has idleAfterHalfClose to finish, so a peer
// that never closes cannot hold the connection and its goroutines.
func pipe(a, b io.ReadWriter) {
	done := make(chan struct{}, 2)
	copyHalf := func(dst, src io.ReadWriter) {
		_, _ = io.Copy(dst, src)
		closeWrite(dst)
		done <- struct{}{}
	}
	go copyHalf(a, b)
	go copyHalf(b, a)
	<-done
	idleAfterClose(a, b)
	<-done
}

// idleAfterHalfClose is how long a connection stays open once one side has
// finished sending; tests shorten it.
var idleAfterHalfClose = 60 * time.Second

// idleAfterClose gives the connections a deadline, once one side has closed.
func idleAfterClose(conns ...any) {
	for _, c := range conns {
		if d, ok := c.(interface{ SetDeadline(time.Time) error }); ok {
			_ = d.SetDeadline(time.Now().Add(idleAfterHalfClose))
		}
	}
}

// closeWrite shuts down the sending side of c, if it supports that.
func closeWrite(c any) {
	switch v := c.(type) {
	case readerConn:
		closeWrite(v.Conn)
	case interface{ CloseWrite() error }:
		_ = v.CloseWrite()
	case *os.File:
		_ = v.Close()
	}
}
