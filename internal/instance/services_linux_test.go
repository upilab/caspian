// Tests for what the host sends the guest about Git.

package instance

import (
	"testing"

	"caspian/internal/config"
	"caspian/internal/protocol"
)

// The configuration's user is Git's author in the VM only in a project with
// a Git service: an entry with a git.
func TestGitAuthorNeedsAGitService(t *testing.T) {
	user := config.User{Name: "Jane Doe", Email: "jane@organization1.example"}
	want := protocol.GitUser{Name: user.Name, Email: user.Email}
	for name, tc := range map[string]struct {
		services []config.HTTPService
		want     protocol.GitUser
	}{
		"no service":            {nil, protocol.GitUser{}},
		"a service without git": {[]config.HTTPService{{Name: "anthropic"}}, protocol.GitUser{}},
		"a Git service": {[]config.HTTPService{{Name: "anthropic"}, {Name: "gitlab", Git: &config.GitAccess{}}},
			want},
	} {
		if got := gitAuthor(config.Config{User: user, Services: tc.services}); got != tc.want {
			t.Errorf("%s: the author is %+v, want %+v", name, got, tc.want)
		}
	}
}
