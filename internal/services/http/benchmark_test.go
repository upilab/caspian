// Loopback benchmark of both paths through the proxy, with the same upstream.
package http

import (
	"bytes"
	"io"
	nethttp "net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"caspian/internal/network"
)

func BenchmarkServiceProxy(b *testing.B) {
	const event = "data: ready\n\n"
	data := bytes.Repeat([]byte("ordinary bytes. "), 4<<20)
	upstream := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		if r.URL.Path == "/stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, event)
			_ = nethttp.NewResponseController(w).Flush()
			return
		}
		_, _ = w.Write(data)
	}))
	defer upstream.Close()
	host := strings.TrimPrefix(upstream.URL, "http://")
	s, err := New(Config{Name: "test", Hosts: []string{host}, Token: Static(testCredential),
		Placeholder: "benchmark-placeholder", Allow: []string{"GET /**"}}, nil, network.NewLogger(io.Discard))
	if err != nil {
		b.Fatal(err)
	}
	proxy := httptest.NewServer(s.handler("http"))
	defer proxy.Close()
	for _, path := range []string{"/body", "/stream"} {
		for _, mode := range []string{"public", "protected"} {
			b.Run(path[1:]+"/"+mode, func(b *testing.B) {
				req, err := nethttp.NewRequest("GET", proxy.URL+path, nil)
				if err != nil {
					b.Fatal(err)
				}
				req.Host = host
				req.Header.Set("Accept-Encoding", "identity")
				if mode == "protected" {
					req.Header.Set("Authorization", "Bearer "+s.Placeholder())
				}
				if path == "/body" {
					b.SetBytes(int64(len(data)))
				}
				var samples []time.Duration
				buf := make([]byte, len(event))
				b.ReportAllocs()
				for b.Loop() {
					start := time.Now()
					resp, err := proxy.Client().Do(req)
					if err != nil {
						b.Fatal(err)
					}
					if path == "/stream" {
						if _, err := io.ReadFull(resp.Body, buf); err != nil || string(buf) != event {
							b.Fatal("missing event")
						}
						samples = append(samples, time.Since(start))
					}
					n, err := io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
					if err != nil || resp.StatusCode != 200 || path == "/body" && n != int64(len(data)) {
						b.Fatalf("status %d, copied %d bytes: %v", resp.StatusCode, n, err)
					}
				}
				if len(samples) > 0 {
					slices.Sort(samples)
					b.ReportMetric(float64(samples[(len(samples)*95-1)/100].Nanoseconds())/1e6, "ms/event-p95")
				}
			})
		}
	}
}
