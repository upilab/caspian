// Tests for the lines of /etc/caspian/git-credentials.
//
// These tests need no VM. They check the lines a service with [services.git.<name>] gets, with
// its username and placeholder.
package git

import (
	"slices"
	"testing"

	"caspian/internal/config"
)

func TestCredentials(t *testing.T) {
	s := config.HTTPService{Name: "gitlab", Hosts: []string{"gitlab.com", "git.organization1.example:8080"},
		Token: "$secret.gitlab_token", Git: &config.GitAccess{Username: "oauth2",
			Placeholder: "$secret.gitlab_token.placeholder"}}
	const placeholder = "glpat-caspianplaceholder00000"
	want := []string{
		"https://oauth2:glpat-caspianplaceholder00000@gitlab.com",
		// A URL may write HTTPS's default port: Git looks for that host too.
		"https://oauth2:glpat-caspianplaceholder00000@gitlab.com:443",
		"https://oauth2:glpat-caspianplaceholder00000@git.organization1.example:8080",
		"http://oauth2:glpat-caspianplaceholder00000@git.organization1.example:8080",
	}
	if got := Credentials(s, placeholder); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	// A user name with characters URLs reserve is written as Git reads it.
	s.Git.Username = "agent@organization1"
	escaped := "https://agent%40organization1:glpat-caspianplaceholder00000@gitlab.com"
	if got := Credentials(s, placeholder)[0]; got != escaped {
		t.Errorf("got %q", got)
	}
	// The patterns of the service's repositories, with and without a user
	// name in the URL, and with and without HTTPS's default port.
	wantRemotes := []string{
		"https://gitlab.com/**", "https://*@gitlab.com/**",
		"https://gitlab.com:443/**", "https://*@gitlab.com:443/**",
		"https://git.organization1.example:8080/**", "https://*@git.organization1.example:8080/**",
		"http://git.organization1.example:8080/**", "http://*@git.organization1.example:8080/**",
	}
	if got := Remotes(s); !slices.Equal(got, wantRemotes) {
		t.Errorf("remotes: got %q, want %q", got, wantRemotes)
	}
	// A host that the entry writes with the default port also matches a URL
	// without it.
	s.Hosts = []string{"gitlab.com:443"}
	wantRemotes = []string{
		"https://gitlab.com:443/**", "https://*@gitlab.com:443/**", "https://gitlab.com/**", "https://*@gitlab.com/**",
		"http://gitlab.com:443/**", "http://*@gitlab.com:443/**",
	}
	if got := Remotes(s); !slices.Equal(got, wantRemotes) {
		t.Errorf("remotes of a host with the default port: got %q, want %q", got, wantRemotes)
	}
	// Without [services.git.<name>], Git does not get the placeholder.
	s.Git = nil
	if got := Credentials(s, placeholder); got != nil {
		t.Errorf("a service without git gives Git nothing: %q", got)
	}
}
