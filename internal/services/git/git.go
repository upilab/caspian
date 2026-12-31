// Package git writes what Git in the VM gets from the services whose entry has a git.
//
// Git gets the services' placeholders from /etc/caspian/git-credentials, in the format of Git's
// store helper: one line per host, over HTTPS. An entry's git.user is the author of commits in
// the repositories whose remote is on the service's hosts. The guest writes both at boot, with the
// configuration that makes Git read them.
//
// Key responsibilities:
//
//   - Lines: [Credentials] returns a service's lines, with its Git username and placeholder; a
//     service whose entry has no git has none.
//   - Remotes: [Remotes] returns the patterns that match the URLs of a service's repositories.
//   - Schemes: HTTPS for every host, and plain HTTP too for a host configured with its own port,
//     as the proxy serves it.
package git

import (
	"net"
	"net/url"
	"strings"

	"caspian/internal/config"
)

// Credentials returns a service's lines of /etc/caspian/git-credentials,
// with its placeholder, in the format of Git's store helper: one per host,
// over HTTPS, and also over plain HTTP for a host configured with its own
// port, as the proxy serves it. An HTTPS host has a second line for the
// default port, which a URL may write or leave out: the helper compares the
// host and its port as text. A service that does not give Git its
// placeholder has none.
func Credentials(s config.HTTPService, placeholder string) []string {
	if s.Git == nil {
		return nil
	}
	var lines []string
	for _, host := range s.Hosts {
		for _, scheme := range schemes(host) {
			for _, name := range remoteHosts(host, scheme) {
				u := url.URL{Scheme: scheme, User: url.UserPassword(s.Git.Username, placeholder), Host: name}
				lines = append(lines, u.String())
			}
		}
	}
	return lines
}

// Remotes returns the patterns that match the URLs of the repositories on a
// service's hosts, for Git's `includeIf "hasconfig:remote.*.url:<pattern>"`:
// two per host and scheme, since a URL may name a user before the host
// (https://oauth2@gitlab.com/group/project.git), and as many again for
// HTTPS's default port, which a URL may write or leave out
// (https://gitlab.com:443/group/project.git).
func Remotes(s config.HTTPService) []string {
	var patterns []string
	for _, host := range s.Hosts {
		for _, scheme := range schemes(host) {
			for _, name := range remoteHosts(host, scheme) {
				patterns = append(patterns, scheme+"://"+name+"/**", scheme+"://*@"+name+"/**")
			}
		}
	}
	return patterns
}

// remoteHosts returns the ways a URL names a service host over a scheme: as
// the entry writes it, and over HTTPS also with or without the default port,
// 443, since the proxy serves both as the same host. Git compares the text,
// so each way needs a credential line and a pattern of its own.
func remoteHosts(host, scheme string) []string {
	if scheme != "https" {
		return []string{host}
	}
	if _, _, err := net.SplitHostPort(host); err != nil {
		return []string{host, host + ":443"}
	}
	if name, found := strings.CutSuffix(host, ":443"); found {
		return []string{host, name}
	}
	return []string{host}
}

// schemes returns the schemes that Git reaches a service host with: HTTPS,
// and plain HTTP too for a host configured with its own port, as the proxy
// serves it.
func schemes(host string) []string {
	if _, _, err := net.SplitHostPort(host); err == nil {
		return []string{"https", "http"}
	}
	return []string{"https"}
}
