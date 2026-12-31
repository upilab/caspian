// Streaming response protection for credential-bearing requests.
//
// Key responsibilities:
//
//   - Keep only a suffix that can still match, so small SSE events can flush before EOF.
//   - Redact the exact request credential from response fields, including late trailers.

package http

import (
	"bytes"
	"errors"
	"io"
	nethttp "net/http"
	"slices"
	"strings"
)

// scanChunk bounds the data scanned in one read, apart from an unfinished match.
const scanChunk = 32 * 1024

// redactor holds the exact values inserted on one request, longest first on a tie.
type redactor struct {
	needles [][]byte
	instead []byte
	onMatch func(section string) // report the location, never the matched bytes
}

// newRedactor bounds the number and size of credential values considered per request.
func newRedactor(token string, inserted []string, placeholder string) (redactor, error) {
	redact := redactor{instead: []byte(placeholder)}
	if token == "" || len(inserted) > 32 {
		return redactor{}, errors.New("invalid credential or too many credential headers")
	}
	seen := map[string]bool{}
	for _, v := range append(inserted, token) {
		if len(v) > scanChunk {
			return redactor{}, errors.New("credential header too long")
		}
		if v != "" && !seen[v] {
			redact.needles = append(redact.needles, []byte(v))
			seen[v] = true
		}
	}
	slices.SortFunc(redact.needles, func(a, b []byte) int { return len(b) - len(a) })
	return redact, nil
}

// scan appends all safe bytes and returns a suffix to consider with the next read.
func (r redactor) scan(dst, data []byte, final bool, section string) ([]byte, []byte) {
	for len(data) > 0 {
		index, length := len(data), 0
		hold := 0
		for _, needle := range r.needles {
			if at := bytes.Index(data, needle); at >= 0 && at < index {
				index, length = at, len(needle)
			}
			if !final {
				for n := min(len(data), len(needle)-1); n > hold; n-- {
					if bytes.Equal(data[len(data)-n:], needle[:n]) {
						hold = n
						break
					}
				}
			}
		}
		if end := len(data) - hold; end <= index {
			return append(dst, data[:end]...), data[end:]
		}
		dst = append(dst, data[:index]...)
		dst = append(dst, r.instead...)
		if r.onMatch != nil {
			r.onMatch(section)
		}
		data = data[index+length:]
	}
	return dst, nil
}

// header redacts credential echoes from names and values. The replacement is a safe HTTP token.
func (r redactor) header(header nethttp.Header, section string) {
	for name, values := range header {
		clean, _ := r.scan(nil, []byte(name), true, section)
		for i, v := range values {
			out, _ := r.scan(nil, []byte(v), true, section)
			values[i] = string(out)
		}
		if string(clean) != name {
			delete(header, name)
			key := nethttp.CanonicalHeaderKey(string(clean))
			header[key] = append(header[key], values...)
		}
	}
}

// redactedBody wraps one upstream body and scans it on demand, without buffering to EOF.
type redactedBody struct {
	io.ReadCloser
	redact  redactor
	trailer nethttp.Header
	input   []byte
	pending int
	output  []byte
	sent    int
	err     error
}

// Read returns filtered bytes, and then the original EOF or a safe read error.
func (b *redactedBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for b.sent == len(b.output) {
		if b.err != nil {
			return 0, b.err
		}
		if b.input == nil {
			b.input = make([]byte, 2*scanChunk)
		}
		n, err := b.ReadCloser.Read(b.input[b.pending:])
		if n == 0 && err == nil {
			return 0, nil
		}
		var tail []byte
		b.output, tail = b.redact.scan(b.output[:0], b.input[:b.pending+n], err == io.EOF, "body")
		b.sent = 0
		b.pending = copy(b.input, tail)
		if err != nil {
			if err != io.EOF {
				err = errors.New("upstream response interrupted")
			}
			b.err = err
			b.redact.header(b.trailer, "trailers")
		}
	}
	n := copy(p, b.output[b.sent:])
	b.sent += n
	return n, nil
}

// identityResponse reports whether the proxy can inspect the wire body without decoding it.
func identityResponse(header nethttp.Header) bool {
	for _, value := range header.Values("Content-Encoding") {
		if v := strings.TrimSpace(value); v != "" && !strings.EqualFold(v, "identity") {
			return false
		}
	}
	return true
}
