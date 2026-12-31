// Package motd writes the welcome that an interactive login in the VM shows.
//
// Caspian's name in large letters, with the instance and its machine beside them, so that nobody
// forgets that they work in Caspian, and notices under them, one line each, for what needs the
// developer.
//
// Key responsibilities:
//
//   - Text: the letters in cyan on a dimmed shade, the instance's name in bold, the details
//     dimmed, and each notice with its command, in the host CLI's colors.
//   - Machine: the instance's name, the CPUs, the memory, the free space in /work and the uptime,
//     read in the VM ([Read]).
//   - Notices: the configured tools that are not installed.
package motd

import (
	"fmt"
	"strings"
	"time"

	"caspian/internal/ui"
)

// letters is Caspian's name in block characters, one string per line.
var letters = [3]string{
	" █▀▀░█▀█░█▀▀░█▀█░▀█▀░█▀█░█▀█",
	" █░░░█▀█░▀▀█░█▀▀░░█░░█▀█░█░█",
	" ▀▀▀░▀░▀░▀▀▀░▀░░░▀▀▀░▀░▀░▀░▀",
}

// shade is the character behind the letters, which is dimmed.
const shade = '░'

// Welcome is what the welcome shows.
type Welcome struct {
	// Instance is the instance's full name, such as organization1.project1.main.
	Instance string
	// Version is Caspian's version.
	Version string
	// CPUs is the number of CPUs.
	CPUs int
	// Memory is the memory the VM has now, in bytes, and MemoryOf its whole memory when the
	// balloon holds a part of it, or zero.
	Memory   uint64
	MemoryOf uint64
	// WorkFree is the free space in /work, in bytes.
	WorkFree uint64
	// Uptime is how long the VM has run.
	Uptime time.Duration
	// Notices are the lines under the letters.
	Notices []Notice
}

// Notice is one line under the letters: what needs the developer, and the
// command that deals with it.
type Notice struct {
	Text    string
	Command string
}

// Text returns the welcome, with p's colors.
func (w Welcome) Text(p *ui.Printer) string {
	memory := size(w.Memory)
	if w.MemoryOf > w.Memory {
		memory += " of " + size(w.MemoryOf)
	}
	details := [3]string{
		p.Paint(ui.Bold, w.Instance),
		p.Paint(ui.Dim, w.Version+" · up "+uptime(w.Uptime)),
		p.Paint(ui.Dim, fmt.Sprintf("%d CPUs · %s RAM · /work %s free", w.CPUs, memory, size(w.WorkFree))),
	}
	var b strings.Builder
	for i, line := range letters {
		b.WriteString(paintLetters(p, line) + "   " + details[i] + "\n")
	}
	for _, n := range w.Notices {
		line := p.Paint(ui.Yellow, "notice:") + " " + n.Text
		if n.Command != "" {
			line += ": " + p.Paint(ui.Command, n.Command)
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// paintLetters colors a line of the letters: the shade dimmed, the rest in
// cyan.
func paintLetters(p *ui.Printer, line string) string {
	var b strings.Builder
	var run []rune
	dim := false
	flush := func() {
		style := ui.Cyan
		if dim {
			style = ui.Dim
		}
		b.WriteString(p.Paint(style, string(run)))
		run = run[:0]
	}
	for _, r := range line {
		if (r == shade) != dim && len(run) > 0 {
			flush()
		}
		dim = r == shade
		run = append(run, r)
	}
	flush()
	return b.String()
}

// MissingTools returns the notice for configured tools that are not
// installed, or none.
func MissingTools(names []string) []Notice {
	switch len(names) {
	case 0:
		return nil
	case 1:
		return []Notice{{Text: names[0] + " is not installed", Command: "caspian-guest tools install"}}
	default:
		list := strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
		return []Notice{{Text: list + " are not installed", Command: "caspian-guest tools install"}}
	}
}

// uptime writes a duration with its two largest units: 2d 21h, 3h 5m or 5m.
func uptime(d time.Duration) string {
	days, hours, minutes := int(d.Hours())/24, int(d.Hours())%24, int(d.Minutes())%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}

// size writes a size in whole GB, or in MB below 1 GB, counting 1024s as
// the VM's settings do.
func size(bytes uint64) string {
	const mb, gb = 1 << 20, 1 << 30
	if bytes < gb {
		return fmt.Sprintf("%d MB", (bytes+mb/2)/mb)
	}
	return fmt.Sprintf("%d GB", (bytes+gb/2)/gb)
}
