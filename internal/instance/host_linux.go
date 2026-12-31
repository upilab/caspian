//go:build linux

// An instance's host process: caspian itself, started in the background by `caspian start`.
//
// It runs until the VM stops, or until `caspian stop` sends SIGTERM, when it asks the guest to
// power off cleanly.
//
// Key responsibilities:
//
//   - VM: starts it with the image, the overlay and the work disk, and the shared folders.
//   - Guest channel: the network, the boot configuration (SSH key, host name, names for machines, shared
//     folders, AGENTS.md and config.yaml), and the ready message with the guest's host key.
//   - State: state.json, written through a new file and a rename, so a symbolic link is
//     replaced, not followed.
//   - The background and the connections: it stops the VM when the last connection closes
//     outside the background (presence_linux.go).

package instance

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"caspian/internal/config"
	"caspian/internal/image"
	"caspian/internal/network"
	"caspian/internal/notices"
	"caspian/internal/protocol"
	"caspian/internal/scheduler"
	"caspian/internal/selfupdate"
	"caspian/internal/ssh"
	"caspian/internal/state"
	"caspian/internal/ui"
	"caspian/internal/vm"
	"caspian/internal/vm/cloudhypervisor"
)

// powerOffTimeout is how long the guest may take to power off when asked.
const powerOffTimeout = 30 * time.Second

// host is the state of a running host process.
type host struct {
	dirs    Dirs
	record  Record
	config  config.Config
	sandbox vm.Sandbox
	state   State
	// presence knows the background and the connections, and stops the instance with its last
	// connection.
	presence *presence
	// readyOnce lets only the guest's first ready message count.
	readyOnce sync.Once
	// mu guards state, which the traffic ticker and the ready message both
	// change and write.
	mu sync.Mutex
}

// sameConnections reports whether the state already holds this background and these kinds of
// connections.
func (h *host) sameConnections(background bool, kinds []string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.state.Background == background && slices.Equal(h.state.Connections, kinds)
}

// booted reports whether the guest reported that it booted.
func (h *host) booted() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.state.Ready
}

// saveState changes the state under mu and writes state.json.
func (h *host) saveState(change func(*State)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	change(&h.state)
	_ = writeJSON(filepath.Join(h.dirs.Run, stateFile), h.state)
}

// regularFile refuses a path that is not a regular file, such as a
// symbolic link to another file.
func regularFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	return nil
}

// RunHost is the host process of the instance in the state folder: it runs
// until the VM stops, or until ctx ends (SIGTERM, from `caspian stop`), when
// it powers the guest off. Its failure is recorded in the run folder's state.
func RunHost(ctx context.Context, home state.Home, stateDir, runDir string) error {
	h := &host{dirs: Dirs{State: stateDir, Run: runDir}}
	err := h.run(ctx, home)
	// The VM has stopped: the other sandboxes get its memory.
	if run := h.config.Paths.Run; run != "" {
		scheduler.Release(run, runDir, h.memoryLimit(home), attach)
	} else {
		scheduler.Unregister(runDir)
	}
	if err != nil {
		h.state.Error = err.Error()
	}
	// The swap held memory of this run only.
	_ = os.Remove(filepath.Join(stateDir, swapFile))
	// The PID goes too: once this process has ended, it may be another's.
	h.saveState(func(s *State) { s.Ready, s.PID = false, 0 })
	return err
}

// memoryLimit returns limits.memory: the one in host.yaml now, or the one the instance started
// with.
func (h *host) memoryLimit(home state.Home) int64 {
	limit, err := config.HostMemoryLimit(home)
	if err != nil || limit <= 0 {
		return h.config.Limits.Memory
	}
	return limit
}

// lowLook is the time between two looks at the instance's memory. A look wakes the guest, so it
// is not more often: every 2 seconds it took 0.23% of one CPU for each idle instance, measured.
// An instance that runs low between two looks goes on with its swap, or with memory from its
// own balloon. lowRetry is the wait after a balance that gave the instance nothing: the other
// sandboxes had nothing to give, and will not have it a moment later.
const (
	lowLook  = 10 * time.Second
	lowRetry = 30 * time.Second
)

// watchMemory looks at the instance's memory until ctx ends, and balances the memory of the
// running sandboxes whenever the instance is low.
func (h *host) watchMemory(ctx context.Context, home state.Home) {
	wait := lowLook
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = lowLook
		has, low := h.low()
		if !low {
			continue
		}
		given, err := scheduler.Rebalance(ctx, h.config.Paths.Run, h.dirs.Run, h.memoryLimit(home), attach)
		// A balance that gave the instance no more than it had.
		if err != nil || !scheduler.Over(given, has) {
			wait = lowRetry
		}
	}
}

// low returns what the instance has, and whether it is low on memory. An instance that has not
// booted, or whose hypervisor or guest does not answer, is not low: a balance could not read it.
func (h *host) low() (has int64, low bool) {
	if !h.booted() {
		return 0, false
	}
	has, _, err := h.sandbox.Memory()
	if err != nil {
		return 0, false
	}
	stats, err := scheduler.AskStats(h.sandbox)
	if err != nil {
		return 0, false
	}
	recommended := h.config.Resources.Memory
	needed, err := scheduler.Needed(stats, recommended)
	return has, err == nil && scheduler.Low(has, needed, recommended)
}

// run starts the VM and serves it until it stops.
func (h *host) run(ctx context.Context, home state.Home) error {
	// The instance stops when ctx ends: by `caspian stop --now`, or by its last connection.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	h.presence = &presence{background: os.Getenv(backgroundEnv) != "", stop: stop,
		changed: func(background bool, kinds []string) {
			// Every connection to a forwarded port comes here: write only what changed.
			if h.sameConnections(background, kinds) {
				return
			}
			h.saveState(func(s *State) { s.Background, s.Connections = background, kinds })
		}}
	h.state = State{PID: os.Getpid(), Started: time.Now().UTC().Truncate(time.Second),
		Background: h.presence.background}
	if err := writeJSON(filepath.Join(h.dirs.Run, stateFile), h.state); err != nil {
		return err
	}
	connections, err := listenPresence(h.dirs)
	if err != nil {
		return fmt.Errorf("the host process's socket: %w", err)
	}
	defer func() { _ = connections.Close() }()
	go serveEach(connections, h.servePresence)
	if err := readJSON(filepath.Join(h.dirs.State, recordFile), &h.record); err != nil {
		return err
	}
	if err := readJSON(filepath.Join(h.dirs.State, configFile), &h.config); err != nil {
		return err
	}
	handler, log, closeLog, err := h.network()
	if err != nil {
		return err
	}
	defer closeLog()
	guestConfig, err := h.guestConfig(home)
	if err != nil {
		return err
	}
	if err := h.addServices(handler, log, &guestConfig); err != nil {
		return err
	}
	mappings, listeners, err := h.listenPorts()
	if err != nil {
		return err
	}
	// `caspian start` balanced the memory and recorded what this instance is given.
	reserved, err := scheduler.Record(h.dirs.Run)
	if err != nil {
		return fmt.Errorf("the record of the instance's memory: %w", err)
	}
	if err := h.startVM(home, reserved.Given); err != nil {
		return err
	}
	// The record that `caspian start` wrote becomes this process's.
	reserved.PID = os.Getpid()
	if err := scheduler.Register(h.dirs.Run, reserved); err != nil {
		_ = h.sandbox.Stop()
		return err
	}
	go handler.Serve(h.sandbox.Listener(protocol.PortTCP), h.sandbox.Listener(protocol.PortDNS))
	go serveEach(h.sandbox.Listener(protocol.PortConfig), func(conn net.Conn) {
		_ = json.NewEncoder(conn).Encode(guestConfig)
	})
	go serveEach(h.sandbox.Listener(protocol.PortReady), h.guestReady)
	for i, listener := range listeners {
		defer func() { _ = listener.Close() }()
		go h.forward(listener, mappings[i].Guest)
	}
	h.saveState(func(s *State) { s.Ports = mappings })
	go h.watchMemory(ctx, home)

	// Once the instance stops, by itself or by a command, it takes no connection anymore.
	defer h.presence.shut()
	stopped := make(chan error, 1)
	go func() { stopped <- h.sandbox.Wait() }()
	traffic := time.NewTicker(2 * time.Second)
	defer traffic.Stop()
	boot := time.NewTimer(bootTimeout)
	defer boot.Stop()
	for {
		select {
		case <-boot.C:
			// A guest that did not report that it booted is stopped, so that it does not keep
			// its memory, and the logs of that boot are kept for the developer.
			if h.booted() {
				continue
			}
			h.presence.shut()
			scheduler.MarkStopping(h.dirs.Run)
			_ = h.powerOff(stopped)
			return fmt.Errorf("the instance did not boot within %s and was stopped; the logs of that boot are in %s",
				bootTimeout, keepFailedBoot(h.dirs))
		case err := <-stopped:
			if err != nil {
				return fmt.Errorf("the VM stopped: %w", err)
			}
			return nil
		case <-ctx.Done():
			h.presence.shut()
			scheduler.MarkStopping(h.dirs.Run)
			return h.powerOff(stopped)
		case <-traffic.C:
			h.saveState(func(s *State) { s.Sent, s.Received = handler.Sent.Load(), handler.Received.Load() })
		}
	}
}

// guestConfig is what the guest receives at boot: Caspian's SSH key, the
// host name, the names for machines, the shared folders, the generated AGENTS.md
// and the configuration file; addServices adds the authority and the
// variables.
func (h *host) guestConfig(home state.Home) (protocol.GuestConfig, error) {
	key, err := ssh.PublicKey(home)
	if err != nil {
		return protocol.GuestConfig{}, err
	}
	tz, err := hostTimezone(h.config.Timezone)
	if err != nil {
		return protocol.GuestConfig{}, err
	}
	guest := protocol.GuestConfig{SSHKey: key, Hostname: h.record.ID().Hostname(), Timezone: tz}
	guest.GitUser = gitAuthor(h.config)
	if agents, err := os.ReadFile(filepath.Join(h.dirs.State, agentsFile)); err == nil {
		guest.AgentsMD = string(agents)
	}
	if config, err := os.ReadFile(filepath.Join(h.dirs.State, showFile)); err == nil {
		guest.ConfigYAML = string(config)
	}
	for _, host := range h.config.Hosts {
		guest.Hosts = append(guest.Hosts, protocol.Host{Name: host.Name, Address: host.Address.String()})
	}
	for i, mount := range h.config.Mounts {
		guest.Shares = append(guest.Shares, protocol.Share{Tag: shareTag(i), Path: mount.Guest})
	}
	return guest, nil
}

// shareTag is the virtiofs tag of the i-th mount.
func shareTag(i int) string {
	return fmt.Sprintf("share%d", i)
}

// network returns the handler of the instance's network, restricted to
// the entries' network.allow and logging to net.log, its logger, and a function that
// closes the log.
func (h *host) network() (*network.Handler, *network.Logger, func(), error) {
	rules, err := network.ParseRules(h.config.NetworkAllow, h.config.HostAddrs())
	if err != nil {
		return nil, nil, nil, fmt.Errorf("network.allow: %w", err)
	}
	upstream, err := network.HostResolver("/etc/resolv.conf")
	if err != nil {
		return nil, nil, nil, err
	}
	logFile, err := os.OpenFile(filepath.Join(h.dirs.State, netLogFile),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, nil, nil, err
	}
	log := network.NewLogger(logFile)
	log.MaxBytes = network.MaxNetLog
	names := network.NewNameTable()
	handler := &network.Handler{
		Rules: rules, Names: names, Log: log, SniffWait: 300 * time.Millisecond,
		DNS: &network.DNS{Rules: rules, Names: names, Log: log, Upstream: upstream},
	}
	return handler, log, func() { _ = logFile.Close() }, nil
}

// startVM starts the VM with the image, the overlay and the work disk, and with the memory that
// the balance gave it, when that is less than its recommended memory.
func (h *host) startVM(home state.Home, given int64) error {
	manifest, err := selfupdate.Current()
	if err != nil {
		return err
	}
	if manifest.Development() {
		return errors.New("this development build has no component manifest; install a local build " +
			"(scripts/build.py) or a release")
	}
	path := func(name string) string {
		c, _ := manifest.Find(name)
		return selfupdate.Path(home, c)
	}
	ref, err := image.ParseRef(h.record.Image, h.record.Org)
	if err != nil {
		return err
	}
	// The disks must be the files Caspian made, not links to other files.
	for _, disk := range []string{image.Store{Paths: h.config.Paths}.Disk(ref),
		filepath.Join(h.dirs.State, overlayFile), filepath.Join(h.dirs.State, workFile)} {
		if err := regularFile(disk); err != nil {
			return fmt.Errorf("a disk of the instance: %w", err)
		}
	}
	backend := &cloudhypervisor.Backend{
		Hypervisor: path("cloud-hypervisor"), Kernel: path("kernel"), Initramfs: path("initramfs"),
	}
	store := image.Store{Paths: h.config.Paths}
	info, err := store.Get(ref)
	if err != nil {
		return err
	}
	// The dev user owns the shared files in the guest. Without dev's ids in
	// the image's record, they have the host user's.
	devUID, devGID := info.DevUID, info.DevGID
	if devUID == 0 || devGID == 0 {
		devUID, devGID = os.Getuid(), os.Getgid()
	}
	var shares []vm.Share
	for i, mount := range h.config.Mounts {
		shares = append(shares, vm.Share{Tag: shareTag(i), Dir: mount.Host, GuestUID: devUID, GuestGID: devGID})
	}
	disks := []vm.Disk{
		{Role: protocol.DiskImage, Path: store.Disk(ref), ReadOnly: true},
		{Role: protocol.DiskOverlay, Path: filepath.Join(h.dirs.State, overlayFile)},
		{Role: protocol.DiskWork, Path: filepath.Join(h.dirs.State, workFile)},
	}
	swap, err := h.newSwap()
	if err != nil {
		return fmt.Errorf("the instance's swap: %w", err)
	}
	if swap != "" {
		disks = append(disks, vm.Disk{Role: protocol.DiskSwap, Path: swap})
	}
	h.sandbox, err = backend.Start(context.Background(), vm.Spec{
		Name:   h.record.ID().String(),
		CPUs:   h.config.Resources.CPU,
		Memory: h.config.Resources.Memory, MemoryAtBoot: given,
		Disks:  disks,
		Shares: shares,
		Ports:  []uint32{protocol.PortTCP, protocol.PortDNS, protocol.PortConfig, protocol.PortReady},
		RunDir: h.dirs.Run,
	})
	return err
}

// newSwap creates the blank swap disk of this run and returns its path, or "" for an instance
// that needs none. The swap is as large as the memory that a balance can take from the instance,
// its recommended memory less its minimum, so the instance can always use its recommended
// memory: what it lacks in memory, it has in swap. The file is sparse and holds guest memory, so
// it is new at every start: one that a killed host process left is removed first.
func (h *host) newSwap() (string, error) {
	path := filepath.Join(h.dirs.State, swapFile)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	// A disk is a whole number of sectors, so the swap is rounded down to a whole number of MB.
	const megabyte = 1 << 20
	size := (h.config.Resources.Memory - h.config.Resources.MemoryMin) / megabyte * megabyte
	if size <= 0 {
		return "", nil
	}
	return path, createDisk(path, size)
}

// guestReady records the guest's ready message: its SSH host key, and that
// `caspian start` may return.
func (h *host) guestReady(conn net.Conn) {
	var ready protocol.GuestReady
	if err := json.NewDecoder(io.LimitReader(conn, 64<<10)).Decode(&ready); err != nil {
		return
	}
	// The guest is untrusted: its first ready message counts, and its host
	// key must be one key on one line.
	h.readyOnce.Do(func() { h.recordReady(ready) })
}

// Bounds on notices sent by the untrusted guest in GuestReady.
const (
	maxGuestNotices      = 8
	maxGuestNoticeKeyLen = 64
	maxGuestNoticeLen    = 256
)

// recordReady records the guest's first ready message.
func (h *host) recordReady(ready protocol.GuestReady) {
	if ssh.ValidHostKey(ready.HostKey) {
		_ = state.WriteFile(filepath.Join(h.dirs.State, hostKeyFile), []byte(ready.HostKey+"\n"), 0o644)
	}
	var cleaned []notices.Notice
	for _, n := range ready.Notices {
		if len(cleaned) >= maxGuestNotices {
			break
		}
		if len(n.Key) > maxGuestNoticeKeyLen {
			n.Key = n.Key[:maxGuestNoticeKeyLen]
		}
		if len(n.Message) > maxGuestNoticeLen {
			n.Message = n.Message[:maxGuestNoticeLen]
		}
		n.Key = strings.TrimSpace(ui.Clean(n.Key))
		n.Message = strings.TrimSpace(ui.Clean(n.Message))
		if n.Message == "" {
			continue
		}
		if !notices.ValidSeverity(n.Severity) {
			n.Severity = notices.SeverityInfo
		}
		cleaned = append(cleaned, n)
	}
	h.saveState(func(s *State) {
		s.Ready, s.GuestProtocol = true, ready.Protocol
		s.Notices = append(s.Notices, cleaned...)
	})
	// An instance that a connection started stops when that connection never comes.
	time.AfterFunc(firstConnectionWait, h.presence.expire)
}

// powerOff asks the guest to power off and waits for the VM to stop; a guest
// that does not answer is stopped.
func (h *host) powerOff(stopped <-chan error) error {
	if conn, err := h.sandbox.Dial(protocol.PortControl); err == nil {
		// A guest that never answers, or answers without end, cannot hold
		// the host process: it waits for one short line, for a while.
		_ = conn.SetDeadline(time.Now().Add(protocol.AnswerTimeout))
		_ = protocol.WriteCommand(conn, protocol.CommandPowerOff)
		_, _ = protocol.ReadAnswer(bufio.NewReader(conn))
		_ = conn.Close()
		select {
		case err := <-stopped:
			return err
		case <-time.After(powerOffTimeout):
		}
	}
	return h.sandbox.Stop()
}

// serveEach hands each connection on a listener to handle, then closes it.
func serveEach(listener net.Listener, handle func(net.Conn)) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = conn.Close() }()
			handle(conn)
		}()
	}
}
