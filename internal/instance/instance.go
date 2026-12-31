// Package instance runs a project's instances.
//
// An instance is a folder in its project's state, $project_state/<name>/, with its two disks, its
// record and the configuration it started with; while it runs, its host process (caspian itself,
// in the background) keeps its sockets, logs and state in a run folder. There is no daemon: every
// command reads these files.
//
// Key responsibilities:
//
//   - Names: [ID], an instance's full name org.project.name, and its host name in the VM.
//   - Files: an instance's folders ([Dirs]), its record ([Record]) and its running state
//     ([State]), written so a reader never sees half a file.
//   - Listing: a project's instances ([List]), and whether one runs ([Running]).
//   - Removal: of an org or a project with everything Caspian keeps of it ([PlanOrgRemoval],
//     [PlanProjectRemoval]).
package instance

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"caspian/internal/notices"
	"caspian/internal/state"
)

// Files of an instance's folder.
const (
	recordFile  = "instance.json"            // the record; internal/image reads its "image"
	configFile  = "config.json"              // the configuration it last started with
	overlayFile = "overlay.img"              // changes outside the home
	workFile    = "work.img"                 // /work, the home layer and the SSH host key
	swapFile    = "swap.img"                 // the swap of this run, deleted when it ends
	netLogFile  = "net.log"                  // the connection log
	hostKeyFile = "ssh_host_ed25519_key.pub" // the instance's SSH host key, as the guest reported it
	agentsFile  = "AGENTS.md"                // the generated agent instructions, sent to the guest at boot
	showFile    = "config.yaml"              // the configuration as config show prints it, sent to the guest
)

// Files of a running instance's run folder.
const (
	hostLogFile = "host.log"   // the host process's output
	stateFile   = "state.json" // the host process's state
)

// instanceComponents are the components an instance's VM starts with, which
// its sandbox record names.
var instanceComponents = []string{"kernel", "initramfs", "cloud-hypervisor"}

// namePattern is what an instance's name may contain.
var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// ID names an instance: org.project.name.
type ID struct {
	Org     string
	Project string
	Name    string
}

// String writes the ID as its full name, org.project.name.
func (id ID) String() string { return id.Org + "." + id.Project + "." + id.Name }

// Hostname is the instance's host name in the VM: project-name, which a
// prompt shows.
func (id ID) Hostname() string {
	return strings.ReplaceAll(id.Project+"-"+id.Name, "_", "-")
}

// ParseID reads an instance's full name, org.project.name.
func ParseID(text string) (ID, error) {
	parts := strings.Split(text, ".")
	if len(parts) != 3 {
		return ID{}, fmt.Errorf("instance %q: want org.project.name", text)
	}
	if err := checkNameParts(text, parts); err != nil {
		return ID{}, err
	}
	return ID{Org: parts[0], Project: parts[1], Name: parts[2]}, nil
}

// checkNameParts checks the parts of a dotted name.
func checkNameParts(text string, parts []string) error {
	for _, part := range parts {
		if !namePattern.MatchString(part) {
			return fmt.Errorf("instance %q: use lower-case letters, digits, - and _, with dots between org, "+
				"project and name", text)
		}
	}
	return nil
}

// Record is an instance's record (instance.json).
type Record struct {
	Org     string `json:"org"`
	Project string `json:"project"`
	Name    string `json:"name"`
	// Image is the image it was created or last recreated on, org/name:version.
	Image string `json:"image"`
	// SetupDir is the project's setup repository, for commands that name the
	// instance from elsewhere.
	SetupDir string `json:"setup_dir"`
	// Created is when it was created.
	Created time.Time `json:"created"`
}

// ID returns the record's instance.
func (r Record) ID() ID { return ID{Org: r.Org, Project: r.Project, Name: r.Name} }

// State is a running instance's state (state.json), which its host process
// writes.
type State struct {
	// PID is the host process.
	PID int `json:"pid"`
	// Started is when the host process started the VM.
	Started time.Time `json:"started"`
	// Ready is true once the guest reported that it booted.
	Ready bool `json:"ready"`
	// GuestProtocol is the protocol version the guest speaks, as it reported
	// it (see protocol.Version).
	GuestProtocol int `json:"guest_protocol,omitempty"`
	// Ports are the entries' ports and the host ports that lead to them.
	Ports []PortMapping `json:"ports,omitempty"`
	// Sent and Received are the bytes of the guest's connections, updated
	// every few seconds.
	Sent     int64 `json:"sent,omitempty"`
	Received int64 `json:"received,omitempty"`
	// Background is true while the instance is in the background, where it runs without a
	// connection, and Connections are the kinds of its open connections, sorted, such as
	// "shell" and "ssh".
	Background  bool     `json:"background,omitempty"`
	Connections []string `json:"connections,omitempty"`
	// Notices are structured notices reported by the guest (during boot today,
	// and later runtime events), shown by `caspian start`.
	Notices []notices.Notice `json:"notices,omitempty"`
	// Error says why the host process stopped, if it failed.
	Error string `json:"error,omitempty"`
}

// PortMapping is a port of the VM and the host port that leads to it.
type PortMapping struct {
	Guest int `json:"guest"`
	Host  int `json:"host"`
}

// Dirs are the folders of one instance.
type Dirs struct {
	// State holds the disks, the record and the connection log.
	State string
	// Run holds the sockets and logs while it runs.
	Run string
}

// DirsOf returns an instance's folders.
func DirsOf(paths state.Paths, id ID) Dirs {
	return Dirs{
		State: paths.Instance(id.Org, id.Project, id.Name),
		Run:   paths.InstanceRun(id.Org, id.Project, id.Name),
	}
}

// readJSON reads a JSON file into v.
func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// writeJSON writes v to a JSON file with [state.WriteFile], so a reader never
// sees half of it.
func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return state.WriteFile(path, append(data, '\n'), 0o600)
}

// ReadRecord reads an instance's record; an instance that does not exist
// gives an error that wraps fs.ErrNotExist.
func ReadRecord(d Dirs) (Record, error) {
	var r Record
	err := readJSON(filepath.Join(d.State, recordFile), &r)
	return r, err
}

// Running returns the state of an instance whose host process runs, and
// false when it is stopped.
func Running(d Dirs) (State, bool) {
	var s State
	if err := readJSON(filepath.Join(d.Run, stateFile), &s); err != nil {
		return State{}, false
	}
	return s, s.PID > 0 && isHostProcess(s.PID, d)
}

// List returns the records of a project's instances, sorted by name.
func List(paths state.Paths, org, project string) ([]Record, error) {
	files, err := filepath.Glob(filepath.Join(paths.ProjectState(org, project), "*", recordFile))
	if err != nil {
		return nil, err
	}
	var records []Record
	for _, path := range files {
		var r Record
		if err := readJSON(path, &r); err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, nil
}

// exists reports whether an instance exists.
func exists(d Dirs) (bool, error) {
	_, err := os.Stat(filepath.Join(d.State, recordFile))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
