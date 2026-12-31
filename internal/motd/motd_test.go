// Tests for the welcome of a login.
//
// These tests need no VM. They check the welcome's text with and without colors, the notice for
// missing tools, and how uptimes and sizes are written.

package motd

import (
	"strings"
	"testing"
	"time"

	"caspian/internal/ui"
)

// example is the welcome that the tests print.
var example = Welcome{
	Instance: "organization1.project1.main", Version: "0.2.0", CPUs: 2, Memory: 4 << 30, WorkFree: 31 << 30,
	Uptime: 69*time.Hour + 25*time.Minute, Notices: MissingTools([]string{"agy"}),
}

func TestText(t *testing.T) {
	var out strings.Builder
	got := example.Text(ui.NewWithColor(&out, false))
	want := " █▀▀░█▀█░█▀▀░█▀█░▀█▀░█▀█░█▀█   organization1.project1.main\n" +
		" █░░░█▀█░▀▀█░█▀▀░░█░░█▀█░█░█   0.2.0 · up 2d 21h\n" +
		" ▀▀▀░▀░▀░▀▀▀░▀░░░▀▀▀░▀░▀░▀░▀   2 CPUs · 4 GB RAM · /work 31 GB free\n" +
		"notice: agy is not installed: caspian-guest tools install\n"
	if got != want {
		t.Errorf("welcome:\n%s\nwant:\n%s", got, want)
	}
}

func TestTextInColor(t *testing.T) {
	var out strings.Builder
	got := example.Text(ui.NewWithColor(&out, true))
	for _, part := range []string{
		"\x1b[1;36m █▀▀\x1b[0m\x1b[2m░\x1b[0m\x1b[1;36m█▀█\x1b[0m", // the letters in cyan, the shade dimmed
		"\x1b[1morganization1.project1.main\x1b[0m",
		"\x1b[2m0.2.0 · up 2d 21h\x1b[0m",
		"\x1b[1;33mnotice:\x1b[0m agy is not installed: \x1b[36mcaspian-guest tools install\x1b[0m",
	} {
		if !strings.Contains(got, part) {
			t.Errorf("the welcome has %q:\n%q", part, got)
		}
	}
}

func TestMissingTools(t *testing.T) {
	if MissingTools(nil) != nil {
		t.Error("no missing tool, no notice")
	}
	for names, want := range map[string]string{
		"pi":                   "pi is not installed",
		"codex pi":             "codex and pi are not installed",
		"claude-code codex pi": "claude-code, codex and pi are not installed",
	} {
		notices := MissingTools(strings.Fields(names))
		if len(notices) != 1 || notices[0].Text != want || notices[0].Command != "caspian-guest tools install" {
			t.Errorf("%s: %v", names, notices)
		}
	}
}

func TestUptimeAndSize(t *testing.T) {
	for d, want := range map[time.Duration]string{
		30 * time.Second: "0m", 5 * time.Minute: "5m", 3*time.Hour + 5*time.Minute: "3h 5m",
		49*time.Hour + 59*time.Minute: "2d 1h",
	} {
		if got := uptime(d); got != want {
			t.Errorf("uptime(%v) = %q, want %q", d, got, want)
		}
	}
	for bytes, want := range map[uint64]string{512 << 20: "512 MB", 4<<30 - 200<<20: "4 GB", 31 << 30: "31 GB"} {
		if got := size(bytes); got != want {
			t.Errorf("size(%d) = %q, want %q", bytes, got, want)
		}
	}
}

// A VM whose balloon holds a part of its memory shows what it has now, of its whole memory.
func TestTextWithABalloon(t *testing.T) {
	var out strings.Builder
	w := example
	w.Memory, w.MemoryOf = 859<<20, 4<<30
	if got := w.Text(ui.NewWithColor(&out, false)); !strings.Contains(got, "2 CPUs · 859 MB of 4 GB RAM · /work") {
		t.Errorf("welcome:\n%s", got)
	}
}
