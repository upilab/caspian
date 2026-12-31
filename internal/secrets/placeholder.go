// Placeholders: the values the VM sees in place of secrets.
//
// A secret's file may name its placeholder; `caspian secret set` proposes one, and a file without
// one gets the same proposal.
//
// Key responsibilities:
//
//   - Proposal: the token's known prefix, so tools that check a token's format accept it, then
//     caspian-placeholder-<name>, which keeps it unique ([ProposePlaceholder]).
//   - Checks: refuses a placeholder that holds the value, is too short, or has characters the
//     proxy does not see as part of a word ([CheckPlaceholder]), without showing it.

package secrets

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// MinPlaceholder is the shortest placeholder accepted, so a placeholder
// cannot turn up in unrelated traffic by chance.
const MinPlaceholder = 16

// placeholderPattern is what a placeholder may contain: the characters the
// proxy treats as part of a word, so it finds the placeholder as a whole.
var placeholderPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// knownPrefixes are the prefixes of well-known tokens. A proposed
// placeholder starts with the longest of them that the token starts with.
// Only a fixed list is used: a rule such as "everything before the last
// dash" could copy part of a random token into the VM.
var knownPrefixes = []string{
	"sk-ant-oat01-", "sk-ant-api03-", // Anthropic: a subscription's token, an API key
	"github_pat_",     // GitHub fine-grained token
	"sk-or-v1-",       // OpenRouter
	"sk-proj-",        // OpenAI project key
	"glpat-", "gldt-", // GitLab personal and deploy tokens
	"ghp_", "gho_", "ghs_", "ghu_", // GitHub classic tokens
	"xoxb-", "xoxp-", // Slack
	"pypi-", "npm_", // package registries
}

// ProposePlaceholder returns the placeholder proposed for a secret: the
// token's known prefix, if any, then caspian-placeholder-<name>, which keeps
// it unique.
func ProposePlaceholder(name, value string) string {
	prefix := ""
	for _, p := range knownPrefixes {
		if strings.HasPrefix(value, p) && len(p) > len(prefix) {
			prefix = p
		}
	}
	return prefix + "caspian-placeholder-" + name
}

// CheckPlaceholder refuses a placeholder that could not stand in for value:
// one holding the value itself, too short, or with characters the proxy does
// not see as part of a word. The message never contains the placeholder,
// which may be a real token pasted by mistake.
func CheckPlaceholder(value, placeholder string) error {
	switch {
	case strings.Contains(placeholder, value):
		return errors.New("the placeholder may not be or contain the secret's value")
	case len(placeholder) < MinPlaceholder:
		return fmt.Errorf("the placeholder needs at least %d characters", MinPlaceholder)
	case !placeholderPattern.MatchString(placeholder):
		return errors.New("the placeholder may contain only letters, digits, '.', '-' and '_'")
	}
	return nil
}
