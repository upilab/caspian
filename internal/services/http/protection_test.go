// Request policy and response redaction against local upstreams and synthetic credentials.
package http

import (
	"bytes"
	"encoding/base64"
	"io"
	nethttp "net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/textproto"
	"strings"
	"testing"

	"caspian/internal/network"
)

const testCredential = "test-access-token-keep-on-host"

func TestCredentialRequestPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, override string
		policy                       []string
		placeholder                  bool
		want                         int
	}{
		{"read", "GET", "/api/v4/projects/a%2Fb", "", []string{"GET /api/v4/**"}, true, 200},
		{"write", "POST", "/api/v4/projects/a%2Fb/merge_requests/", "",
			[]string{"POST /api/v4/projects/**/merge_requests"}, true, 200},
		{"descendant", "PUT", "/api/v4/projects/1/merge_requests/1/other", "",
			[]string{"PUT /api/v4/projects/**/merge_requests/*"}, true, 403},
		{"public", "GET", "/api/other", "", []string{}, false, 200},
		{"explicit all", "POST", "/api/other", "", []string{"* /**"}, true, 200},
		{"empty", "GET", "/api/v4/projects/1", "", []string{}, true, 403},
		{"wrong method", "POST", "/api/v4/projects/1", "", []string{"GET /api/v4/*"}, true, 403},
		{"wrong path", "GET", "/api/other", "", []string{"GET /api/v4/*"}, true, 403},
		{"dot segment", "GET", "/api/v4/%2e%2e/other", "", []string{"GET /api/v4/*"}, true, 403},
		{"double escape", "GET", "/api/v4/%252e%252e/other", "", []string{"GET /api/v4/*"}, true, 403},
		{"override", "POST", "/api/v4/notes", "DELETE", []string{"POST /api/v4/notes"}, true, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads, calls := 0, 0
			s := newService(t, Config{Name: "test", Hosts: []string{"gitlab.example"}, Allow: tc.policy,
				Token: func() (string, error) { reads++; return testCredential, nil }})
			s.transport = roundTripper(func(req *nethttp.Request) (*nethttp.Response, error) {
				calls++
				if tc.placeholder != strings.Contains(req.Header.Get("Authorization"), testCredential) {
					t.Error("upstream authentication did not match request policy")
				}
				if tc.name == "write" && req.URL.EscapedPath() != "/api/v4/projects/a%2Fb/merge_requests" {
					t.Errorf("unexpected upstream path: %s", req.URL.EscapedPath())
				}
				return &nethttp.Response{StatusCode: 200, Header: make(nethttp.Header), Body: nethttp.NoBody,
					Request: req}, nil
			})
			r := httptest.NewRequest(tc.method, "https://gitlab.example"+tc.path, nil)
			if tc.placeholder {
				r.Header.Set("Authorization", "Bearer "+s.Placeholder())
			}
			if tc.override != "" {
				r.Header.Set("X-HTTP-Method-Override", tc.override)
			}
			w := httptest.NewRecorder()
			s.handler("https").ServeHTTP(w, r)
			wantReads, wantCalls := 0, 0
			if tc.want == 200 {
				wantCalls = 1
				if tc.placeholder {
					wantReads = 1
				}
			}
			if w.Code != tc.want || reads != wantReads || calls != wantCalls {
				t.Errorf("status %d, secret reads %d, upstream calls %d; want %d/%d/%d",
					w.Code, reads, calls, tc.want, wantReads, wantCalls)
			}
		})
	}
}

func TestRedactsUpstreamResponse(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("oauth2:" + testCredential))
	upstream := httptest.NewTLSServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		if r.Header.Get("Accept-Encoding") != "identity" {
			t.Error("credential-bearing request must use identity encoding")
		}
		w.Header().Set("X-Echo", r.Header.Get("Authorization"))
		w.Header().Set("Trailer", "X-Late")
		w.WriteHeader(200)
		_, _ = io.WriteString(w, "unchanged / "+testCredential[:9])
		if f, ok := w.(nethttp.Flusher); ok {
			f.Flush()
		}
		_, _ = io.WriteString(w, testCredential[9:]+" / "+encoded)
		w.Header().Set("X-Late", testCredential)
	}))
	defer upstream.Close()
	s := newService(t, Config{Name: "gitlab", Hosts: []string{"gitlab.example"}, Token: Static(testCredential)})
	r, _ := nethttp.NewRequest("GET", "https://gitlab.example/api/v4/user", nil)
	r.SetBasicAuth("oauth2", s.Placeholder())
	r.Header.Set("Accept-Encoding", "gzip")
	resp := roundTrip(t, s, upstream, r)
	body, err := io.ReadAll(resp.Body)
	want := "unchanged / " + s.Placeholder() + " / " + s.Placeholder()
	if err != nil || resp.StatusCode != 200 || string(body) != want ||
		resp.Header.Get("X-Echo") != s.Placeholder() || resp.Trailer.Get("X-Late") != s.Placeholder() {
		t.Errorf("unexpected protected response: status %d, headers %v, trailers %v, body %q, err %v",
			resp.StatusCode, resp.Header, resp.Trailer, body, err)
	}
}

func TestRedactsInformationalHeaders(t *testing.T) {
	upstream := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, _ *nethttp.Request) {
		w.Header().Set("X-Echo", testCredential)
		w.WriteHeader(103)
		w.Header().Del("X-Echo")
		_, _ = io.WriteString(w, "unchanged")
	}))
	defer upstream.Close()
	host := strings.TrimPrefix(upstream.URL, "http://")
	s := newService(t, Config{Name: "test", Hosts: []string{host}, Token: Static(testCredential)})
	proxy := httptest.NewServer(s.handler("http"))
	defer proxy.Close()
	echo := make(chan string, 1)
	trace := &httptrace.ClientTrace{Got1xxResponse: func(_ int, headers textproto.MIMEHeader) error {
		echo <- headers.Get("X-Echo")
		return nil
	}}
	req := httptest.NewRequest("GET", proxy.URL, nil).WithContext(httptrace.WithClientTrace(t.Context(), trace))
	req.RequestURI = ""
	req.Host = host
	req.Header.Set("Authorization", "Bearer "+s.Placeholder())
	resp, err := proxy.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	select {
	case got := <-echo:
		if got != s.Placeholder() {
			t.Error("an informational response exposed its upstream credential")
		}
	default:
		t.Error("upstream 103 was not forwarded")
	}
}

// Only the first replacement in each response creates an event, even for late trailers.
func TestRedactionLog(t *testing.T) {
	upstream := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		if r.URL.Path == "/clean" {
			_, _ = io.WriteString(w, "unchanged")
			return
		}
		switch r.URL.Path {
		case "/early":
			w.Header().Set("X-Echo", testCredential)
			w.WriteHeader(103)
			w.Header().Del("X-Echo")
		case "/all":
			w.Header().Set("X-Echo", testCredential)
		}
		w.Header().Set("Trailer", "X-Late")
		if r.URL.Path != "/late" {
			_, _ = io.WriteString(w, testCredential[:5])
			_ = nethttp.NewResponseController(w).Flush()
			_, _ = io.WriteString(w, testCredential[5:]+testCredential)
		} else {
			_, _ = io.WriteString(w, "unchanged")
		}
		w.Header().Set("X-Late", testCredential)
	}))
	defer upstream.Close()
	host := strings.TrimPrefix(upstream.URL, "http://")
	s := newService(t, Config{Name: "test", Hosts: []string{host}, Token: Static(testCredential)})
	for _, tc := range []struct{ path, section string }{
		{"/early", "headers"}, {"/all", "headers"}, {"/split", "body"}, {"/late", "trailers"}, {"/clean", ""},
	} {
		t.Run(tc.path, func(t *testing.T) {
			var log bytes.Buffer
			s.log = network.NewLogger(&log)
			r := httptest.NewRequest("GET", upstream.URL+tc.path+"?private=hidden", nil)
			r.Header.Set("Authorization", "Bearer "+s.Placeholder())
			w := httptest.NewRecorder()
			s.handler("http").ServeHTTP(w, r)
			if tc.path == "/late" && w.Result().Trailer.Get("X-Late") != s.Placeholder() {
				t.Error("late trailer was not redacted")
			}
			if strings.Contains(log.String(), testCredential) || strings.Contains(log.String(), "hidden") {
				t.Fatal("log exposed the credential or query")
			}
			var got []string
			for _, line := range bytes.Split(bytes.TrimSpace(log.Bytes()), []byte("\n")) {
				e, err := network.ParseEvent(line)
				if err != nil {
					t.Fatal(err)
				}
				if e.Decision == "redacted" {
					got = append(got, e.Reason)
				}
			}
			if tc.section == "" {
				if len(got) != 0 || w.Body.String() != "unchanged" {
					t.Error("clean response changed or logged as redacted")
				}
				return
			}
			if len(got) != 1 || got[0] != "credential found in response "+tc.section {
				t.Errorf("redactions = %v, want first location %q", got, tc.section)
			}
		})
	}
}

func TestBlocksUnscannableCredentialResponse(t *testing.T) {
	upstream := httptest.NewTLSServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, _ *nethttp.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("X-Echo", testCredential)
		_, _ = io.WriteString(w, testCredential)
	}))
	defer upstream.Close()
	s := newService(t, Config{Name: "gitlab", Hosts: []string{"gitlab.example"}, Token: Static(testCredential)})
	r, _ := nethttp.NewRequest("GET", "https://gitlab.example/api/v4/user", nil)
	r.Header.Set("Authorization", "Bearer "+s.Placeholder())
	resp := roundTrip(t, s, upstream, r)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 502 || strings.Contains(string(body), testCredential) || resp.Header.Get("X-Echo") != "" {
		t.Error("an unscannable response did not fail safely")
	}
}

func TestRedactorFlushesSafeEvents(t *testing.T) {
	redact, err := newRedactor(testCredential, nil, "safe-placeholder")
	if err != nil {
		t.Fatal(err)
	}
	var chunks [][]byte
	for _, input := range []string{"data: hi\n\n", testCredential[:9], testCredential[9:]} {
		chunks = append(chunks, []byte(input))
	}
	var tail []byte
	for i, want := range []string{"data: hi\n\n", "", "safe-placeholder"} {
		out, rest := redact.scan(nil, append(tail, chunks[i]...), false, "body")
		tail = bytes.Clone(rest)
		if string(out) != want {
			t.Errorf("chunk %d: got %q, want %q", i, out, want)
		}
	}
}

func BenchmarkResponseRedaction(b *testing.B) {
	redact, _ := newRedactor(testCredential, []string{"Bearer " + testCredential}, "safe-placeholder")
	data := bytes.Repeat([]byte("an ordinary streaming response\n"), 1<<21)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		body := &redactedBody{ReadCloser: io.NopCloser(bytes.NewReader(data)), redact: redact}
		if _, err := io.Copy(io.Discard, body); err != nil {
			b.Fatal(err)
		}
	}
}
