// The connection log: one JSON line per decision, which `caspian net log` shows.
//
// [Logger] stamps each [Event] with the time, and can bound the log's size for instances and
// builds.
//
// Key responsibilities:
//
//   - Events: [Event] is one decision: its kind, the name and where it came from, the address and
//     port, and the deciding rule or the reason.
//   - Writing: [Logger.Log] stamps an event with the time in UTC and writes it as one JSON line;
//     several goroutines can log at the same time.
//   - Size: past [Logger.MaxBytes], which instances and builds set to [MaxNetLog], one last line
//     says that the log is full and later events are not logged.

package network

import (
	"encoding/json"
	"io"
	"sync"
	"time"
)

// Event is one line of the connection log.
type Event struct {
	Time     string `json:"time"`
	Kind     string `json:"kind"`     // "connection", "dns", "service" or "log"
	Decision string `json:"decision"` // "allowed", "blocked", "failed", "redacted", "closed" or "full"
	Name     string `json:"name,omitempty"`
	Source   string `json:"source,omitempty"` // where the name came from: "tls", "http" or "dns"
	Address  string `json:"address,omitempty"`
	Port     uint16 `json:"port,omitempty"`
	Rule     string `json:"rule,omitempty"` // the allow entry that decided, as written
	Reason   string `json:"reason,omitempty"`
}

// Logger writes events as JSON lines.
type Logger struct {
	mu sync.Mutex
	w  io.Writer
	// MaxBytes, when set, bounds what the logger writes, so a guest that
	// makes connections without end cannot fill the disk; past it, one last
	// line says that later events are not logged.
	MaxBytes int64
	written  int64
}

// MaxNetLog is the size net.log may reach, for the instances and builds that
// set Logger.MaxBytes: far more than real work logs.
const MaxNetLog = 64 << 20

// NewLogger returns a logger that writes to w.
func NewLogger(w io.Writer) *Logger {
	return &Logger{w: w}
}

// Log writes one event, stamped with the current time.
func (l *Logger) Log(e Event) {
	e.Time = time.Now().UTC().Format(time.RFC3339Nano)
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.MaxBytes > 0 && l.written >= l.MaxBytes {
		return
	}
	if l.MaxBytes > 0 && l.written+int64(len(line))+1 > l.MaxBytes {
		full, _ := json.Marshal(Event{Time: e.Time, Kind: "log", Decision: "full",
			Reason: "the log reached its size limit; later events are not logged"})
		line, l.written = full, l.MaxBytes
	}
	n, _ := l.w.Write(append(line, '\n'))
	l.written += int64(n)
}
