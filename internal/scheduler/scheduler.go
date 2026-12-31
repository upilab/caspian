// Package scheduler balances the memory of the running sandboxes.
//
// A sandbox, an instance or the builder VM, has a minimum and a recommended memory, and gets a
// part of limits.memory between the two at each start and each stop; vCPUs are shared, not counted.
// There is no daemon: each running sandbox leaves a record in its run folder, and the command that
// starts or stops one balances.
//
// Key responsibilities:
//
//   - Records: [Register] and [Unregister] write and remove a sandbox's sandbox.json; [Running]
//     reads those whose process still runs, and [Record] reads one.
//   - A start and a stop: [Reserve] balances for a new sandbox and records it in one step, under
//     the run folder's lock, and refuses one that does not fit with a [FullError], which lists
//     what runs; [Release] removes a record and gives the other sandboxes their memory.
//   - The calculation: [Balance] gives each sandbox its share of the limit.
//   - The limit: [RequireLimit] refuses to start a sandbox while limits.memory is not set, and
//     [MachineMemory] reads the machine's memory to say how much there is.
package scheduler

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"caspian/internal/state"
)

// recordFile is a running sandbox's record in its run folder.
const recordFile = "sandbox.json"

// Sandbox is a running sandbox's record.
type Sandbox struct {
	// Name is what the sandbox runs, such as organization1.project1.main or a build.
	Name string `json:"name"`
	// PID is the process that runs it; the record counts while it lives.
	PID int `json:"pid"`
	// Memory is its recommended memory in bytes, which it boots with as its size and never
	// passes. MemoryMin is its minimum.
	Memory    int64 `json:"memory"`
	MemoryMin int64 `json:"memory_min,omitempty"`
	// Given is what the balance gave it when it started, in bytes: it boots with that much, and
	// counts that much until its hypervisor answers.
	Given int64 `json:"given,omitempty"`
	// Stopping is true once the sandbox's process has begun to stop it: a start waits for its
	// end, instead of counting memory that is about to be free.
	Stopping bool `json:"stopping,omitempty"`
	// Components are the versions of the components the VM started with, by
	// name: `caspian cleanup` keeps them while it runs, since a reboot inside
	// the VM reads the kernel and initramfs again.
	Components map[string]string `json:"components,omitempty"`
	// Dir is its run folder, where the record was read; it is not written.
	Dir string `json:"-"`
}

// Register records a running sandbox in its run folder.
func Register(runDir string, s Sandbox) error {
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return state.WriteFile(filepath.Join(runDir, recordFile), data, 0o600)
}

// Record reads the record in a sandbox's run folder.
func Record(runDir string) (Sandbox, error) {
	var s Sandbox
	data, err := os.ReadFile(filepath.Join(runDir, recordFile))
	if err != nil {
		return s, err
	}
	s.Dir = runDir
	return s, json.Unmarshal(data, &s)
}

// MarkStopping writes into a sandbox's record that it stops. It needs no lock: the record is
// its process's own.
func MarkStopping(runDir string) {
	if s, err := Record(runDir); err == nil && !s.Stopping {
		s.Stopping = true
		_ = Register(runDir, s)
	}
}

// Unregister removes a sandbox's record.
func Unregister(runDir string) {
	_ = os.Remove(filepath.Join(runDir, recordFile))
}

// Running returns the sandboxes whose process still runs, from the records
// under the run folder.
func Running(run string) ([]Sandbox, error) {
	var running []Sandbox
	err := filepath.WalkDir(run, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
			return filepath.SkipDir
		}
		if err != nil || d.Name() != recordFile {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		var s Sandbox
		if json.Unmarshal(data, &s) == nil && Alive(s.PID) {
			s.Dir = filepath.Dir(path)
			running = append(running, s)
		}
		return nil
	})
	return running, err
}

// Holding is a running sandbox in a refusal: what it has, and what it occupies.
type Holding struct {
	Name string
	// Has is the memory it has now, in bytes. Occupied is what its programs and its kernel use
	// of it, or -1 when its guest did not say.
	Has, Occupied int64
}

// FullError is a refusal by memory: what needs it, how much can be free for it, and what runs,
// with what each sandbox has and occupies, so the user sees what to stop.
type FullError struct {
	// Need says what needs how much; a caller may say it in its own words.
	Need string
	// Free is the memory that is free or can be freed, and Limit is limits.memory, in bytes.
	Free, Limit int64
	Running     []Holding
}

// Error writes the need and what can be free on the first line, then one line for each running
// sandbox, the largest first.
func (e *FullError) Error() string {
	running := slices.Clone(e.Running)
	slices.SortStableFunc(running, func(a, b Holding) int {
		return cmp.Or(cmp.Compare(b.Has, a.Has), strings.Compare(a.Name, b.Name))
	})
	width := 0
	for _, r := range running {
		width = max(width, len(r.Name))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s, but only %s of limits.memory (%s) is free or can be freed. Running now:", e.Need,
		Size(e.Free), Size(e.Limit))
	for _, r := range running {
		fmt.Fprintf(&b, "\n  %-*s  has %s", width, r.Name, Size(r.Has))
		if r.Occupied >= 0 {
			fmt.Fprintf(&b, ", occupies %s", Size(r.Occupied))
		}
	}
	return b.String()
}

// RequireLimit refuses to start a sandbox while limits.memory is not set:
// Caspian never guesses how much of the machine its VMs may use. The message
// says where to set it and how much memory the machine has.
func RequireLimit(limit int64) error {
	if limit > 0 {
		return nil
	}
	message := "limits.memory is not set: add `memory: <size>` under limits in ~/.caspian/host.yaml"
	if total, err := MachineMemory(); err == nil {
		message += fmt.Sprintf(" (this machine has %s)", Size(total))
	}
	return errors.New(message)
}

// MachineMemory returns the machine's memory, from /proc/meminfo.
func MachineMemory() (int64, error) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, fmt.Errorf("read the machine's memory: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		var kb int64
		if _, err := fmt.Sscanf(line, "MemTotal: %d kB", &kb); err == nil {
			return kb << 10, nil
		}
	}
	return 0, errors.New("/proc/meminfo has no MemTotal")
}

// Size writes a size in GB or MB.
func Size(bytes int64) string {
	if bytes >= 1<<30 && bytes%(1<<30) == 0 {
		return fmt.Sprintf("%dGB", bytes>>30)
	}
	return fmt.Sprintf("%dMB", bytes>>20)
}
