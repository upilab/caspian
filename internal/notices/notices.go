// Package notices shares ephemeral VM notices as JSON between caspian-init, caspian-guest and the host.
//
// Today caspian-init records startup notices (such as falling back to UTC when an image lacks the
// requested time zone) in [File] on /run (cleared on reboot) for `caspian-guest motd` and sends
// them to the host in protocol.GuestReady; runtime events (such as OOM, crashes or update
// notices) can use the same structured [Notice] type and [Store] later.
//
// Key responsibilities:
//
//   - Model: [Notice] with Key, Severity ([SeverityInfo], [SeverityWarning], [SeverityError]),
//     Message and Timestamp.
//   - Store: [Store] reads and atomically writes [File] as JSON, with [Store.Add], [Store.Set]
//     (replace by key) and [Store.Delete] (remove by key).
package notices

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// File is where the VM stores ephemeral notices as JSON for `caspian-guest motd`
// to read on interactive logins.
const File = "/run/caspian/notices.json"

// maxBytes bounds [File] (16 KiB) so an unexpectedly large file cannot slow logins.
const maxBytes = 16 * 1024

// Severity classifies how urgent a notice is.
type Severity string

// Supported severities for a [Notice].
const (
	SeverityInfo    Severity = "info"
	SeverityWarning Severity = "warning"
	SeverityError   Severity = "error"
)

// ValidSeverity reports whether s is one of the defined notice severities.
func ValidSeverity(s Severity) bool {
	return s == SeverityInfo || s == SeverityWarning || s == SeverityError
}

// Notice is one structured notice from the VM (at boot or at runtime).
type Notice struct {
	// Key identifies the source or topic (such as "timezone"), so [Store.Set]
	// and [Store.Delete] can replace or clear it without duplicates.
	Key string `json:"key,omitempty"`
	// Severity is info, warning or error.
	Severity Severity `json:"severity,omitempty"`
	// Message is the human-readable text shown to the developer.
	Message string `json:"message"`
	// Timestamp is when the notice was recorded (UTC).
	Timestamp time.Time `json:"timestamp,omitempty"`
}

// Store reads and atomically updates notices in a JSON file (typically [File]).
type Store struct {
	Path string
}

// Read returns all notices stored in s.Path (bounded by maxBytes), or nil when
// the file does not exist or cannot be read.
func (s Store) Read() []Notice {
	f, err := os.Open(s.Path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return nil
	}
	var items []Notice
	if err := json.Unmarshal(data, &items); err != nil {
		return nil
	}
	return items
}

// Write atomically writes items as formatted JSON to s.Path. When items is
// empty, it removes s.Path if it exists.
func (s Store) Write(items []Notice) error {
	if len(items) == 0 {
		if err := os.Remove(s.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := s.Path + ".caspian-tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

// Add appends n to s.Path, ignoring a notice with an empty message.
func (s Store) Add(n Notice) error {
	n, ok := normalize(n)
	if !ok {
		return nil
	}
	items := append(s.Read(), n)
	return s.Write(items)
}

// Set replaces any existing notice with the same Key in s.Path, or appends n
// when no matching Key exists (or when n.Key is empty).
func (s Store) Set(n Notice) error {
	n, ok := normalize(n)
	if !ok {
		return nil
	}
	items := s.Read()
	if n.Key != "" {
		replaced := false
		out := make([]Notice, 0, len(items)+1)
		for _, item := range items {
			if item.Key != n.Key {
				out = append(out, item)
				continue
			}
			if !replaced {
				out = append(out, n)
				replaced = true
			}
		}
		if replaced {
			return s.Write(out)
		}
	}
	return s.Write(append(items, n))
}

// Delete removes every notice with the given key from s.Path.
func (s Store) Delete(key string) error {
	if key == "" {
		return nil
	}
	items := s.Read()
	out := make([]Notice, 0, len(items))
	for _, item := range items {
		if item.Key != key {
			out = append(out, item)
		}
	}
	return s.Write(out)
}

// normalize trims Key and Message, defaults Severity to SeverityInfo and fills
// Timestamp with the current UTC time when unset.
func normalize(n Notice) (Notice, bool) {
	n.Key = strings.TrimSpace(n.Key)
	n.Message = strings.TrimSpace(n.Message)
	if n.Message == "" {
		return Notice{}, false
	}
	if !ValidSeverity(n.Severity) {
		n.Severity = SeverityInfo
	}
	if n.Timestamp.IsZero() {
		n.Timestamp = time.Now().UTC().Truncate(time.Second)
	}
	return n, true
}
