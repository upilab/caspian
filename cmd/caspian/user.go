// The developer's name and email, which `caspian setup` asks for.
//
// host.yaml gets them as user.name and user.email, and Git in the VMs of every org commits with
// them until an org, a project or an instance sets its own.
//
// Key responsibilities:
//
//   - Proposal: the name and email of Git's own configuration on this machine ([hostGitUser]).
//   - Questions: one for the name and one for the email, where Enter accepts the proposal and a
//     question without one is asked until it is answered ([askUser]).

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"caspian/internal/config"
	"caspian/internal/ui"
)

// hostGitUser returns the name and email of Git's own configuration on this
// machine, which the questions propose; each is empty when Git has none, or
// is not installed. Tests replace it.
var hostGitUser = func(ctx context.Context) config.User {
	get := func(key string) string {
		out, err := exec.CommandContext(ctx, "git", "config", "--get", key).Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	return config.User{Name: get("user.name"), Email: get("user.email")}
}

// askUser asks for what user lacks of the developer's name and email, and
// returns the answers alone. Enter accepts a proposal; a question without
// one is asked again until it has an answer, and input that ends before
// that is an error: setup does not go on without them on a terminal.
func askUser(ctx context.Context, in io.Reader, out io.Writer, user, proposed config.User) (config.User, error) {
	_, _ = fmt.Fprintln(out, "Git in the VMs commits with your name and email. Enter accepts the value in brackets.")
	// One reader for all the questions, so that a line read ahead is not lost.
	lines := bufio.NewReader(in)
	ask := func(question, proposal string) (string, error) {
		if proposal != "" {
			question += " [" + ui.Clean(proposal) + "]"
		}
		for {
			_, _ = fmt.Fprint(out, question+" ")
			line, err := readLine(ctx, lines)
			if err != nil {
				return "", err
			}
			switch answer := strings.TrimSpace(line); {
			case answer != "":
				return answer, nil
			case proposal != "":
				return proposal, nil
			case !strings.HasSuffix(line, "\n"):
				return "", errors.New("the input ended without your name and email: answer the questions, or " +
					"run `caspian setup --name <name> --email <email>`")
			}
		}
	}
	var answers config.User
	var err error
	if user.Name == "" {
		if answers.Name, err = ask("Your name?", proposed.Name); err != nil {
			return config.User{}, err
		}
	}
	if user.Email == "" {
		if answers.Email, err = ask("Your email?", proposed.Email); err != nil {
			return config.User{}, err
		}
	}
	return answers, nil
}

// userText writes a name and email as Git shows an author, and what is
// missing in words.
func userText(user config.User) string {
	switch {
	case user.Name != "" && user.Email != "":
		return user.Name + " <" + user.Email + ">"
	case user.Name != "":
		return user.Name + ", no email"
	case user.Email != "":
		return "no name, " + user.Email
	}
	return "no name and no email"
}
