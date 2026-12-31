// The Manager of a project's instances, and the listing behind `caspian status`.
//
// Both work on every system; starting and stopping instances needs Linux (lifecycle_linux.go).
//
// Key responsibilities:
//
//   - Manager: an instance's ID, the configuration of one instance (the project's plus its
//     sections of the project's files), and the image version caspian.yaml names.
//   - Listing: the status of every instance on the machine, and whether it is behind its
//     caspian.yaml ([AllStatuses]).

package instance

import (
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"caspian/internal/config"
	"caspian/internal/image"
	"caspian/internal/protocol"
	"caspian/internal/scheduler"
	"caspian/internal/selfupdate"
	"caspian/internal/state"
)

// Manager runs the instances of one project.
type Manager struct {
	// Home is ~/.caspian.
	Home state.Home
	// Config is the project's merged configuration.
	Config config.Config
	// Merged is the same with each value's origin, for the configuration
	// part of the generated AGENTS.md; nil leaves the file out.
	Merged *config.Merged
	// SetupDir is the project's setup repository.
	SetupDir string
	// Manifest names the components this Caspian needs.
	Manifest selfupdate.Manifest
	// Caspian is this Caspian's version.
	Caspian string
	// Out receives progress messages.
	Out io.Writer
	// CreateMountFolders creates the missing host folders of the mounts
	// (--create-mount-folders) instead of refusing to start.
	CreateMountFolders bool
}

// dirs returns an instance's folders.
func (m Manager) dirs(id ID) Dirs { return DirsOf(m.Config.Paths, id) }

// ID returns the ID of an instance name of the project, or of org/project/name.
func (m Manager) ID(name string) (ID, error) {
	return ID{Org: m.Config.Org, Project: m.Config.Project.Name, Name: name}, checkNameParts(name, []string{name})
}

// ForInstance returns the manager with the configuration of one instance of
// the project: the project's, plus the instance's sections of its files. It
// fails when no file declares the instance (main needs none) or the
// configuration does not load.
func (m Manager) ForInstance(name string) (Manager, error) {
	merged, err := config.Load(config.Options{Dir: m.SetupDir, Org: m.Config.Org, Instance: name, Home: m.Home})
	if err != nil {
		return m, err
	}
	m.Config, m.Merged = merged.Config, merged
	return m, nil
}

// projectConfig returns the project's configuration without any instance's
// sections: what its image is built from, the same for every instance.
func (m Manager) projectConfig() (config.Config, error) {
	if m.Merged == nil || m.Merged.Instance == "" {
		return m.Config, nil
	}
	merged, err := config.Load(config.Options{Dir: m.SetupDir, Org: m.Config.Org, Home: m.Home})
	if err != nil {
		return config.Config{}, err
	}
	return merged.Config, nil
}

// imageRef returns the image version caspian.yaml names.
func (m Manager) imageRef() (image.Ref, error) {
	return image.ParseRef(m.Config.Project.Image, m.Config.Org)
}

// Status is one line of `caspian status`.
type Status struct {
	Record Record
	// Running is true while the host process runs.
	Running bool
	// Ready is true once the guest booted.
	Ready bool
	// Behind is true when the instance's image is not the version
	// caspian.yaml names, until `caspian recreate`; Current is that version.
	Behind  bool
	Current string
	// Ports are its forwarded ports while it runs.
	Ports []PortMapping
	// CPU and Memory are its resources: those it last started with, or its
	// project's. Memory is its recommended memory.
	CPU    int
	Memory int64
	// Has is the memory it has now, and Given what the balance gave it, in bytes, while it
	// runs and its hypervisor answers; zero otherwise.
	Has, Given int64
	// Over is true when it holds more than it was given: it took memory back from its balloon,
	// or its balloon is switched off. An instance whose balloon is still filling is not over.
	Over bool
	// Background is true while it runs in the background, and Connections are the kinds of its
	// open connections, sorted.
	Background  bool
	Connections []string
	// Usage is true when its guest answered in time what follows. Occupied is what it occupies
	// of its memory, in bytes, as the memory balance counts it. Load holds its load averages of
	// the last 1, 5 and 15 minutes. Disks maps / and /work to their used and total bytes.
	// The guest is untrusted: its numbers are checked and bounded.
	// Swapped is what it moved to its swap for lack of memory, in bytes.
	Usage    bool
	Occupied int64
	Swapped  int64
	Load     [3]float64
	Disks    map[string][2]int64
}

// usageWait is how long [FillUsage] waits for the answers of all guests together. A guest
// answers in milliseconds, so one that hangs costs this once, however many hang.
const usageWait = 500 * time.Millisecond

// maxLoad bounds the load that a guest reports, so that a wrong number cannot break a line.
const maxLoad = 9999

// FillUsage asks the hypervisor of each running instance for the memory it has now, and its
// guest for what it occupies, its load and its disks, for the commands that show them. It asks
// all at the same time, and an instance whose guest does not answer within [usageWait] stays
// without the guest's numbers. [AllStatuses] leaves all of this out: shell completion calls
// that for every TAB.
func FillUsage(paths state.Paths, statuses []Status) {
	type answer struct {
		i     int
		stats protocol.GuestStats
		ok    bool
	}
	limit := time.After(usageWait)
	answers := make(chan answer, len(statuses))
	var hypervisors sync.WaitGroup
	asked := 0
	for i := range statuses {
		s := &statuses[i]
		if !s.Running {
			continue
		}
		d := DirsOf(paths, s.Record.ID())
		hypervisors.Add(1)
		go func() {
			defer hypervisors.Done()
			s.Has, s.Given, s.Over = memoryNow(d)
		}()
		if s.Ready {
			asked++
			go func() {
				stats, ok := guestStats(d)
				answers <- answer{i, stats, ok}
			}()
		}
	}
	hypervisors.Wait()
	for ; asked > 0; asked-- {
		select {
		case a := <-answers:
			if a.ok {
				statuses[a.i].setUsage(a.stats)
			}
		case <-limit:
			return
		}
	}
}

// setUsage takes what a guest answered, when its memory numbers can be true.
func (s *Status) setUsage(stats protocol.GuestStats) {
	occupied, err := scheduler.Occupied(stats, s.Memory)
	if err != nil {
		return
	}
	s.Usage, s.Occupied, s.Swapped = true, occupied, scheduler.Swapped(stats, s.Memory)
	for i, load := range stats.Load {
		if load > 0 { // false for a NaN too
			s.Load[i] = min(load, maxLoad)
		}
	}
	s.Disks = map[string][2]int64{}
	for _, mount := range []string{"/", "/work"} {
		if disk := stats.Disks[mount]; disk[0] >= 0 && disk[0] <= disk[1] {
			s.Disks[mount] = disk
		}
	}
}

// LoadPercent is the load of the last minute as a share of the instance's vCPUs, in percent:
// above 100, programs wait for a CPU.
func (s Status) LoadPercent() int {
	if s.CPU <= 0 {
		return 0
	}
	return int(s.Load[0]*100/float64(s.CPU) + 0.5)
}

// OccupiedPercent is the share of the memory it has now that the instance occupies, in percent.
func (s Status) OccupiedPercent() int {
	if s.MemoryNow() <= 0 {
		return 0
	}
	return int(min(s.Occupied*100/s.MemoryNow(), 100))
}

// MemoryNow is the memory the instance has now: what its hypervisor says while it runs, and
// its recommended memory otherwise.
func (s Status) MemoryNow() int64 {
	if s.Has > 0 {
		return s.Has
	}
	return s.Memory
}

// AllStatuses returns the state of every instance on this machine, of every
// org and project, sorted by org, project and name. Whether one is behind its
// caspian.yaml comes from its setup repository, when that still loads.
func AllStatuses(home state.Home, paths state.Paths) ([]Status, error) {
	files, err := filepath.Glob(filepath.Join(paths.State, "*", "*", "*", recordFile))
	if err != nil {
		return nil, err
	}
	projects := map[string]*config.Config{} // by setup repository and instance; nil when it does not load
	var statuses []Status
	for _, file := range files {
		var r Record
		if err := readJSON(file, &r); err != nil {
			return nil, err
		}
		d := Dirs{State: filepath.Dir(file), Run: paths.InstanceRun(r.Org, r.Project, r.Name)}
		s, running := Running(d)
		status := Status{Record: r, Running: running, Ready: running && s.Ready}
		if running {
			status.Ports = s.Ports
			status.Background, status.Connections = s.Background, s.Connections
		}
		key := r.SetupDir + "\x00" + r.Name
		project, seen := projects[key]
		if !seen {
			opts := config.Options{Dir: r.SetupDir, Org: r.Org, Instance: r.Name, Home: home}
			merged, err := config.Load(opts)
			if err != nil {
				// An instance whose file is gone or does not load: the
				// project's configuration, as the tolerant commands use.
				opts.Instance = ""
				merged, err = config.Load(opts)
			}
			if err == nil {
				project = &merged.Config
			}
			projects[key] = project
		}
		if project != nil {
			if ref, err := image.ParseRef(project.Project.Image, r.Org); err == nil {
				status.Behind, status.Current = r.Image != ref.String(), ref.Version
			}
			status.CPU, status.Memory = project.Resources.CPU, project.Resources.Memory
		}
		var started config.Config
		if readJSON(filepath.Join(d.State, configFile), &started) == nil && started.Resources.CPU > 0 {
			status.CPU, status.Memory = started.Resources.CPU, started.Resources.Memory
		}
		statuses = append(statuses, status)
	}
	slices.SortFunc(statuses, func(a, b Status) int {
		return strings.Compare(a.Record.ID().String(), b.Record.ID().String())
	})
	return statuses, nil
}

// FindByName returns the instances called name, of every org and project.
func FindByName(paths state.Paths, name string) ([]ID, error) {
	files, err := filepath.Glob(filepath.Join(paths.State, "*", "*", name, recordFile))
	if err != nil {
		return nil, err
	}
	var ids []ID
	for _, file := range files {
		dir := filepath.Dir(file)
		ids = append(ids, ID{Org: filepath.Base(filepath.Dir(filepath.Dir(dir))),
			Project: filepath.Base(filepath.Dir(dir)), Name: name})
	}
	return ids, nil
}
