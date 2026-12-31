// Request policies for credential-bearing requests.
//
// Key responsibilities:
//
//   - Compile provider-independent method/path rules before serving an instance.
//   - Check the path before reading a credential. Preserve URL-encoded project IDs.

package http

import (
	"fmt"
	nethttp "net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// requestRule keeps the configured rule for the connection log.
type requestRule struct {
	text   string
	method string
	path   *regexp.Regexp
}

// parseRule compiles a whole-path glob. A single star stays within a segment.
func parseRule(text string) (requestRule, error) {
	method, pattern, ok := strings.Cut(text, " ")
	if !ok || method == "" || method != "*" && !uppercase(method) || !strings.HasPrefix(pattern, "/") ||
		strings.ContainsAny(pattern, "?%#;\\") || strings.Contains(pattern, "***") ||
		strings.ContainsFunc(pattern, unicode.IsSpace) || strings.ContainsFunc(pattern, unicode.IsControl) {
		return requestRule{}, fmt.Errorf("request rule %q must be METHOD /path; use uppercase or * for the method", text)
	}
	quoted := regexp.QuoteMeta(pattern)
	re, err := regexp.Compile("^" + strings.NewReplacer(`\*\*`, ".*", `\*`, "[^/]*").Replace(quoted) + "$")
	if err != nil {
		return requestRule{}, fmt.Errorf("invalid pattern in request rule %q", text)
	}
	return requestRule{text, method, re}, nil
}

// uppercase limits methods to unambiguous uppercase names, including for wildcard rules.
func uppercase(method string) bool {
	return !strings.ContainsFunc(method, func(r rune) bool { return r < 'A' || r > 'Z' })
}

// ValidateRule checks a single rule while the configuration still knows its source.
func ValidateRule(text string) error {
	_, err := parseRule(text)
	return err
}

// parseRules builds the runtime representation of one list.
func parseRules(values []string) ([]requestRule, error) {
	rules := make([]requestRule, 0, len(values))
	for _, text := range values {
		rule, err := parseRule(text)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

// refusal returns the reason to deny injection, or sets the checked path for forwarding.
func (s *Service) refusal(r *nethttp.Request) string {
	if len(r.Header.Values("Upgrade")) != 0 || r.Method == nethttp.MethodConnect {
		return "the proxy cannot inspect this transport"
	}
	wire, decoded, ok := checkedPath(r)
	if !ok {
		return "ambiguous request method or path"
	}
	// Either interpretation can forbid the request, but the same allow rule must
	// cover both. In particular, keep encoded slashes inside a namespaced ID.
	for _, rule := range s.block {
		if (rule.method == "*" || rule.method == r.Method) &&
			(rule.path.MatchString(wire) || rule.path.MatchString(decoded)) {
			return "matched http.block: " + rule.text
		}
	}
	for _, rule := range s.allow {
		if (rule.method == "*" || rule.method == r.Method) &&
			rule.path.MatchString(wire) && rule.path.MatchString(decoded) {
			r.URL.Path, r.URL.RawPath = decoded, wire
			return ""
		}
	}
	return "no http.allow rule matches"
}

// checkedPath canonicalizes each segment separately. Never let a query or a
// method override change the operation after the policy has been checked.
func checkedPath(r *nethttp.Request) (wire, decoded string, ok bool) {
	decoded = r.URL.Path
	if r.URL.Opaque != "" || !uppercase(r.Method) || len(r.Header.Values("X-HTTP-Method-Override")) != 0 ||
		len(r.Header.Values("X-Method-Override")) != 0 || len(r.Header.Values("X-HTTP-Method")) != 0 ||
		!strings.HasPrefix(decoded, "/") || strings.Contains(decoded, "//") ||
		strings.ContainsAny(decoded, "%\\;?#") || strings.ContainsFunc(decoded, unicode.IsControl) {
		return "", "", false
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || query.Has("_method") {
		return "", "", false
	}
	for part := range strings.SplitSeq(decoded, "/") {
		if part == "." || part == ".." {
			return "", "", false
		}
	}
	parts := strings.Split(r.URL.EscapedPath(), "/")
	for i, part := range parts {
		segment, err := url.PathUnescape(part)
		if err != nil {
			return "", "", false
		}
		parts[i] = url.PathEscape(segment)
	}
	wire = strings.Join(parts, "/")
	if len(decoded) > 1 && strings.HasSuffix(decoded, "/") {
		if !strings.HasSuffix(wire, "/") {
			return "", "", false
		}
		decoded, wire = strings.TrimSuffix(decoded, "/"), strings.TrimSuffix(wire, "/")
	}
	return wire, decoded, true
}
