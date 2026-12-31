// Package doctor checks that a machine can run Caspian.
//
// `caspian doctor` and `caspian setup` use it. Each check says what is wrong and how to fix it; a
// failure stops Caspian from working, a warning does not.
//
// Key responsibilities:
//
//   - Prerequisites: KVM and virtiofsd, checked before anything is installed ([Prerequisites]).
//   - Installation: the components and their checksums, the host kernel, the SSH Include line and
//     limits.memory ([Run]).
//   - Report: one line per finding, in a fixed order ([Print]).
package doctor

import (
	"fmt"
	"io"

	"caspian/internal/scheduler"
	"caspian/internal/selfupdate"
	"caspian/internal/ssh"
	"caspian/internal/state"
	"caspian/internal/ui"
)

// Level says how serious a finding is.
type Level string

// The levels of a finding: a failure stops Caspian from working, a warning
// does not.
const (
	OK      Level = "ok"
	Warning Level = "warn"
	Failure Level = "FAIL"
)

// Finding is the result of one check.
type Finding struct {
	Level Level
	// Check names what was checked, such as "KVM".
	Check string
	// Detail says what was found and, when something is wrong, what to do.
	Detail string
}

// Prerequisites checks what Caspian needs from the machine before anything
// is installed: KVM and virtiofsd. A failure's detail names the fix.
func Prerequisites() []Finding {
	return []Finding{checkKVM(), checkVirtiofsd()}
}

// Run makes every check and returns the findings in a fixed order;
// memoryLimit is host.yaml's limits.memory, 0 when unset.
func Run(home state.Home, m selfupdate.Manifest, memoryLimit int64) []Finding {
	var findings []Finding
	findings = append(findings, checkKVM(), checkHostKernel(), checkMemoryLimit(memoryLimit))
	findings = append(findings, checkComponents(home, m)...)
	findings = append(findings, checkVirtiofsd())
	findings = append(findings, checkSSHInclude(home))
	return findings
}

// Print writes the findings, one per line, and reports whether none failed.
func Print(w io.Writer, findings []Finding) bool {
	p := ui.New(w)
	passed := true
	for _, f := range findings {
		// The detail stays plain, not dimmed: it is the finding itself.
		subject := fmt.Sprintf("%-18s  %s", f.Check, p.Commands(f.Detail))
		switch f.Level {
		case OK:
			p.Status(ui.Green, "ok", subject, "")
		case Warning:
			p.Status(ui.Yellow, "warning", subject, "")
		default:
			p.Status(ui.Red, "failed", subject, "")
			passed = false
		}
	}
	return passed
}

// checkComponents checks that each component of the manifest is stored with
// its checksum. A missing one is only a warning: Caspian downloads it on
// first use.
func checkComponents(home state.Home, m selfupdate.Manifest) []Finding {
	if m.Development() {
		return []Finding{{Warning, "components", "a development build has no component manifest, so the " +
			"components cannot be checked"}}
	}
	statuses, err := selfupdate.Check(home, m)
	if err != nil {
		return []Finding{{Failure, "components", err.Error()}}
	}
	findings := make([]Finding, 0, len(m.Components))
	for i, c := range m.Components {
		name := c.Name + " " + c.Version
		switch statuses[i] {
		case selfupdate.Present:
			findings = append(findings, Finding{OK, c.Name, c.Version + ", checksum verified"})
		case selfupdate.Missing:
			findings = append(findings, Finding{Warning, c.Name, name + " is not downloaded yet; " +
				"`caspian setup` downloads it"})
		default:
			findings = append(findings, Finding{Failure, c.Name, fmt.Sprintf("%s does not match its checksum; "+
				"`caspian setup` downloads it again", home.Short(selfupdate.Path(home, c)))})
		}
	}
	return findings
}

// checkSSHInclude checks that ~/.ssh/config includes Caspian's SSH
// configuration before any Host or Match block, where it applies to every
// host. Its absence is a warning: the first `caspian start` offers to add it.
func checkSSHInclude(home state.Home) Finding {
	if ssh.HasInclude(home) {
		return Finding{OK, "SSH Include", "~/.ssh/config includes Caspian's SSH configuration"}
	}
	return Finding{Warning, "SSH Include", "`" + ssh.IncludeLine + "` is not at the top of ~/.ssh/config, " +
		"before any Host block, so `ssh <name>.caspian` does not work; the first `caspian start` offers to add it"}
}

// checkMemoryLimit reports limits.memory, which must be set before a VM
// starts; a project could still set it, so its absence is a warning.
func checkMemoryLimit(limit int64) Finding {
	if err := scheduler.RequireLimit(limit); err != nil {
		return Finding{Warning, "memory limit", err.Error() + "; caspian start and image builds refuse to start a VM " +
			"until it is set"}
	}
	detail := scheduler.Size(limit) + " for all VMs together"
	if total, err := scheduler.MachineMemory(); err == nil {
		detail += " (this machine has " + scheduler.Size(total) + ")"
	}
	return Finding{OK, "memory limit", detail}
}
