// Reading the server name a client asks for from the first bytes of its connection.
//
// The name is the TLS server name of a ClientHello, parsed by crypto/tls, or the HTTP Host
// header. Nothing is decrypted: the bytes are only peeked at, at most 16 KiB, and then sent on as
// they are.
//
// Key responsibilities:
//
//   - TLS: reads the whole record that holds the ClientHello and lets crypto/tls parse its server
//     name, through a connection that only replays those bytes.
//   - HTTP: for a request that starts with a known method, waits for the end of the headers and
//     takes the Host header, without its port.
//   - No name: a client that sends nothing within the wait, as in server-first protocols such as
//     SSH, or that speaks another protocol, gives no name.

package network

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	"net"
	"strings"
	"time"
)

// maxSniff bounds how much of a connection is buffered to find the name: a
// whole TLS record, or the HTTP request headers.
const maxSniff = 16 * 1024

// errStopHandshake ends the parsing handshake once the ClientHello is read.
var errStopHandshake = errors.New("ClientHello read")

// sniffName peeks at the start of a connection, without consuming it from br,
// and returns the server name the client asks for and where it came from
// ("tls" or "http"). It returns empty strings for other protocols, or if the
// client sends nothing within wait (server-first protocols such as SSH).
func sniffName(conn net.Conn, br *bufio.Reader, wait time.Duration) (name, source string) {
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	defer func() { _ = conn.SetReadDeadline(time.Time{}) }()
	first, err := br.Peek(1)
	if err != nil {
		return "", ""
	}
	if first[0] == 0x16 { // TLS handshake record
		return tlsServerName(br), "tls"
	}
	if host := httpHost(br); host != "" {
		return host, "http"
	}
	return "", ""
}

// tlsServerName reads the TLS record holding the ClientHello and returns its
// server name, by letting crypto/tls parse it.
func tlsServerName(br *bufio.Reader) string {
	header, err := br.Peek(5)
	if err != nil {
		return ""
	}
	length := int(header[3])<<8 | int(header[4])
	if length > maxSniff {
		return ""
	}
	record, err := br.Peek(5 + length)
	if err != nil {
		return ""
	}
	var name string
	config := &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		name = hello.ServerName
		return nil, errStopHandshake
	}}
	_ = tls.Server(&replayConn{r: bytes.NewReader(record)}, config).Handshake()
	return name
}

// httpHost returns the Host header of an HTTP/1 request, without its port.
func httpHost(br *bufio.Reader) string {
	start, err := br.Peek(4)
	if err != nil || !looksLikeHTTP(start) {
		return ""
	}
	// Wait for more bytes only while the end of the headers has not arrived:
	// asking for a fixed size would wait for bytes a short request never sends.
	headers, _ := br.Peek(br.Buffered())
	for !bytes.Contains(headers, []byte("\r\n\r\n")) && len(headers) < maxSniff {
		if _, err := br.Peek(len(headers) + 1); err != nil {
			break // the client stopped sending, or the wait is over
		}
		headers, _ = br.Peek(br.Buffered())
	}
	for _, line := range strings.Split(string(headers), "\r\n")[1:] {
		key, value, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(key), "host") {
			host := strings.TrimSpace(value)
			if h, _, err := net.SplitHostPort(host); err == nil {
				host = h
			}
			return normalizeName(host)
		}
	}
	return ""
}

// looksLikeHTTP reports whether data starts with an HTTP method (its first
// four bytes are enough).
func looksLikeHTTP(data []byte) bool {
	for _, method := range []string{"GET ", "POST", "PUT ", "HEAD", "DELE", "PATC", "OPTI", "CONN"} {
		if bytes.HasPrefix(data, []byte(method)) {
			return true
		}
	}
	return false
}

// replayConn is a net.Conn that reads recorded bytes and discards writes, so
// crypto/tls can parse a ClientHello without a real peer.
type replayConn struct {
	net.Conn
	r *bytes.Reader
}

func (c *replayConn) Read(p []byte) (int, error)       { return c.r.Read(p) }
func (c *replayConn) Write(p []byte) (int, error)      { return len(p), nil }
func (c *replayConn) Close() error                     { return nil }
func (c *replayConn) SetDeadline(time.Time) error      { return nil }
func (c *replayConn) SetReadDeadline(time.Time) error  { return nil }
func (c *replayConn) SetWriteDeadline(time.Time) error { return nil }
func (c *replayConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *replayConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
