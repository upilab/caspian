// Reading the connection log for `caspian net log`.
//
// The VM chose the names in the log, so everything it shows is made printable and kept to one
// line.
//
// Key responsibilities:
//
//   - Lines: one line per decision, with its time, kind, destination and the deciding rule or
//     reason ([FormatEvent]).
//   - Suggestions: the allow rules that would allow what was blocked (--suggest), host names
//     only, without the names for machines of network.hosts ([Suggest]).
//   - Safety: [Printable] keeps escape sequences from driving the developer's terminal.

package network

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"caspian/internal/ui"
)

// ParseEvent reads one line of the connection log.
func ParseEvent(line []byte) (Event, error) {
	var e Event
	err := json.Unmarshal(line, &e)
	return e, err
}

// FormatEvent writes an event as one line: time, decision, kind,
// destination, and the deciding rule or the reason.
func FormatEvent(e Event) string {
	when := e.Time
	if t, err := time.Parse(time.RFC3339Nano, e.Time); err == nil {
		when = t.Local().Format(time.TimeOnly)
	}
	destination := e.Name
	if e.Address != "" {
		address := e.Address
		if e.Port != 0 {
			address = net.JoinHostPort(e.Address, strconv.Itoa(int(e.Port)))
		}
		destination = strings.TrimSpace(destination + " " + address)
	} else if e.Port != 0 {
		destination += ":" + strconv.Itoa(int(e.Port))
	}
	why := e.Reason
	if e.Rule != "" {
		why = strings.TrimSpace("rule " + e.Rule + "; " + e.Reason)
		why = strings.TrimSuffix(why, ";")
	}
	return fmt.Sprintf("%s  %-7s  %-10s  %s  %s", when, e.Decision, e.Kind, oneLine(destination), oneLine(why))
}

// oneLine cleans one line of the log with [ui.Clean]: the VM chose the names
// in it, and a line break in one would add lines of its own.
func oneLine(text string) string {
	return strings.NewReplacer("\n", "?", "\t", " ").Replace(ui.Clean(text))
}

// suggestable reports whether a name can become an allow entry: a host name
// of letters, digits, hyphens and dots, and nothing that the rules read as
// more (a wildcard, "*" or a tcp:// entry), since the VM chose it.
func suggestable(name string) bool {
	name = strings.TrimSuffix(name, ".")
	if name == "" || len(name) > 253 || !strings.Contains(name, ".") {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
			if !letter && c != '-' && c != '_' {
				return false
			}
		}
	}
	return true
}

// Suggest returns the allow entries that would allow the blocked connections
// and names of events, in the order they first appear. A name on the web
// ports becomes a bare name; another port or a connection without a name
// becomes a tcp:// entry. Leaked placeholders are never suggested: they are
// refused on purpose. Nor are the names for machines in hosts (in lower case):
// the VM finds them in /etc/hosts, and the DNS lookups some tools still make
// for them (an IPv6 address) are no connection to allow.
func Suggest(events []Event, hosts map[string]netip.Addr) []string {
	var entries []string
	add := func(entry string) {
		if entry != "" && !slices.Contains(entries, entry) {
			entries = append(entries, entry)
		}
	}
	for _, e := range events {
		if e.Decision != "blocked" || strings.Contains(e.Reason, "placeholder") {
			continue
		}
		if e.Name != "" && !suggestable(e.Name) {
			continue // a name the VM made up to become a rule
		}
		if _, ok := hosts[strings.ToLower(strings.TrimSuffix(e.Name, "."))]; ok {
			continue
		}
		switch {
		case e.Kind == "dns" || (e.Name != "" && (e.Port == 80 || e.Port == 443)):
			add(e.Name)
		case e.Name != "" && e.Port != 0:
			add(fmt.Sprintf("tcp://%s:%d", e.Name, e.Port))
		case e.Address != "" && e.Port != 0:
			add("tcp://" + net.JoinHostPort(e.Address, strconv.Itoa(int(e.Port))))
		}
	}
	return entries
}

// WriteSuggestion writes rules as the lines to add to a configuration file:
// an entry, named after the project, whose network.allow holds them.
func WriteSuggestion(w io.Writer, project string, rules []string) error {
	if len(rules) == 0 {
		_, err := fmt.Fprintln(w, "# nothing was blocked")
		return err
	}
	quoted := make([]string, len(rules))
	for i, rule := range rules {
		quoted[i] = strconv.Quote(rule)
	}
	_, err := fmt.Fprintf(w, "services:\n  %s:\n    network:\n      allow: [%s]\n", project, strings.Join(quoted, ", "))
	return err
}
