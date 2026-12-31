// Tests for the questions about the developer's name and email, and for what `caspian setup`
// does with the answers and with its --name and --email.

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"caspian/internal/config"
	"caspian/internal/state"
)

func TestAskUser(t *testing.T) {
	proposed := config.User{Name: "Jane Doe", Email: "jane@organization1.example"}
	typed := config.User{Name: "Jane D.", Email: "jd@example.org"}
	for _, tc := range []struct {
		answers        string
		user, proposed config.User
		want           config.User
	}{
		{"\n\n", config.User{}, proposed, proposed}, // Enter accepts each proposal
		{"  Jane D.  \njd@example.org\n", config.User{}, proposed, typed},
		{"\njd@example.org\n", config.User{}, proposed, config.User{Name: "Jane Doe", Email: "jd@example.org"}},
		{"", config.User{}, proposed, proposed}, // the input ended: the proposals
		// Without a proposal, a question is asked until it has an answer.
		{"\n\nJane D.\n \njd@example.org\n", config.User{}, config.User{}, typed},
		// What is set already is not asked for.
		{"jd@example.org\n", config.User{Name: "Jane Doe"}, config.User{}, config.User{Email: "jd@example.org"}},
	} {
		var out bytes.Buffer
		// A terminal gives one line for each read.
		in := iotest.OneByteReader(strings.NewReader(tc.answers))
		got, err := askUser(context.Background(), in, &out, tc.user, tc.proposed)
		if err != nil || got != tc.want {
			t.Errorf("answers %q: got %+v, %v; want %+v", tc.answers, got, err, tc.want)
		}
		if tc.proposed == proposed && (!strings.Contains(out.String(), "Your name? [Jane Doe] ") ||
			!strings.Contains(out.String(), "Your email? [jane@organization1.example] ")) {
			t.Errorf("the questions show the proposals: %q", out.String())
		}
		if tc.user.Name != "" && strings.Contains(out.String(), "Your name?") {
			t.Errorf("a name that is set is asked for: %q", out.String())
		}
	}
	// Input that ends before an answer, with nothing proposed, stops setup.
	var out bytes.Buffer
	if _, err := askUser(context.Background(), strings.NewReader("Jane Doe\n"), &out, config.User{},
		config.User{}); err == nil || !strings.Contains(err.Error(), "caspian setup --name <name> --email <email>") {
		t.Errorf("the input ended before the email: %v", err)
	}
}

// Without a terminal, setup asks nothing: it writes what --name and --email
// give into host.yaml, says what is still missing, and refuses an option for
// a value that host.yaml has. org add asks nothing anywhere.
func TestSetupUserWithoutATerminal(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	saved := hostGitUser
	t.Cleanup(func() { hostGitUser = saved })
	hostGitUser = func(context.Context) config.User {
		t.Error("without a terminal, nothing is proposed")
		return config.User{}
	}
	home := state.Home{User: user, Dir: filepath.Join(user, ".caspian")}
	cmd := newSetupCommands(&globals{})[0]
	step := func(given config.User) (string, error) {
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetIn(strings.NewReader(""))
		err := ensureUser(cmd, home, given)
		return out.String(), err
	}
	const missing = "not set: run `caspian setup"
	if out, err := step(config.User{}); err != nil || !strings.Contains(out,
		"user.name and user.email not set: run `caspian setup --name <name> --email <email>`") {
		t.Errorf("nothing given: %q, %v", out, err)
	}
	if _, err := os.Stat(home.HostFile()); err == nil {
		t.Error("without a name and an email, setup writes no host.yaml")
	}
	if out, err := step(config.User{Name: "Jane Doe"}); err != nil ||
		!strings.Contains(out, "user.email not set: run `caspian setup --email <email>`") ||
		!strings.Contains(out, "user = Jane Doe, no email") {
		t.Errorf("--name alone: %q, %v", out, err)
	}
	if out, err := step(config.User{Email: "jane@organization1.example"}); err != nil ||
		strings.Contains(out, missing) ||
		!strings.Contains(out, "user = Jane Doe <jane@organization1.example>") {
		t.Errorf("--email after it: %q, %v", out, err)
	}
	// Setup run again, over an installation: it shows what host.yaml has.
	if out, err := step(config.User{}); err != nil ||
		!strings.Contains(out, "Jane Doe <jane@organization1.example>") || !strings.Contains(out, "~/.caspian/host.yaml") {
		t.Errorf("run again: %q, %v", out, err)
	}
	if _, err := step(config.User{Name: "Jane D."}); err == nil ||
		!strings.Contains(err.Error(), "~/.caspian/host.yaml already sets user.name; change it there") {
		t.Errorf("--name for a name that is set: %v", err)
	}
	if got, err := config.HostUser(home); err != nil ||
		got != (config.User{Name: "Jane Doe", Email: "jane@organization1.example"}) {
		t.Errorf("host.yaml's user: %+v, %v", got, err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"org", "add", "organization1"}, &stdout, &stderr); code != 0 {
		t.Fatalf("org add: %s", stderr.String())
	}
	data, _ := os.ReadFile(filepath.Join(home.Org("organization1"), "org.yaml"))
	if !strings.Contains(string(data), "#~ user:") || strings.Contains(string(data), "\nuser:") {
		t.Errorf("a new org has user as an example only, since it has host.yaml's:\n%s", data)
	}
}
