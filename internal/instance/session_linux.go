//go:build linux

// What `caspian shell`, `status <name>` and `logs` ask a running instance.
//
// The commands go over the control channel, and only to a guest that speaks this binary's
// protocol version.
//
// Key responsibilities:
//
//   - Shell: a login shell in /work or a command, with a terminal when stdin is one, forwarding
//     input and window sizes, and returning the exit code.
//   - Observation: the guest's processes.
//   - Logs: the end of the guest's console, the hypervisor's and the host process's logs, and the
//     services' lines of the connection log.

package instance

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/term"

	"caspian/internal/protocol"
	"caspian/internal/scheduler"
	"caspian/internal/ui"
	"caspian/internal/vm/cloudhypervisor"
)

// maxGuestJSON bounds the processes and statistics a guest sends.
const maxGuestJSON = 16 << 20

// sameProtocol refuses to send commands to a guest that speaks another
// protocol version than this binary: one that an earlier or later Caspian
// started, which keeps running until the instance restarts.
func sameProtocol(id ID, s State) error {
	if s.GuestProtocol == protocol.Version {
		return nil
	}
	return ui.WithHelp(fmt.Errorf("instance %s runs the guest of another Caspian version (protocol %d; this "+
		"Caspian's is %d)", id, s.GuestProtocol, protocol.Version),
		fmt.Sprintf("restart it to use this Caspian's guest: `caspian restart %s`", id.Name))
}

// control connects to a running instance's control channel and sends a
// command; it returns the connection, positioned after the guest's "OK" for
// commands that answer one.
func (m Manager) control(id ID, command string, wantOK bool) (net.Conn, *bufio.Reader, error) {
	d := m.dirs(id)
	s, running := Running(d)
	if !running || !s.Ready {
		return nil, nil, ui.WithHelp(fmt.Errorf("instance %s is not running", id),
			fmt.Sprintf("start it with `caspian start %s`", id.Name))
	}
	if err := sameProtocol(id, s); err != nil {
		return nil, nil, err
	}
	conn, err := (&cloudhypervisor.Backend{}).Attach(d.Run).Dial(protocol.PortControl)
	if err != nil {
		return nil, nil, err
	}
	if err := protocol.WriteCommand(conn, command); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	reader := bufio.NewReader(conn)
	if wantOK {
		_ = conn.SetReadDeadline(time.Now().Add(protocol.AnswerTimeout))
		answer, err := protocol.ReadAnswer(reader)
		if err != nil {
			_ = conn.Close()
			return nil, nil, err
		}
		_ = conn.SetReadDeadline(time.Time{})
		if answer != "OK\n" {
			_ = conn.Close()
			return nil, nil, errors.New(strings.TrimSpace(strings.TrimPrefix(answer, "ERROR ")))
		}
	}
	return conn, reader, nil
}

// Shell opens a login shell in an instance, in /work, or, with argv, runs
// that command; it returns the exit code. With stdin a
// terminal, the session gets one; otherwise a command's output keeps
// standard output and error apart, as scripts expect. When ctx ends (Ctrl-C
// without a terminal, which in a session goes to the VM), the session ends.
func (m Manager) Shell(ctx context.Context, id ID, argv []string, stdin, stdout, stderr *os.File) (int, error) {
	terminal := term.IsTerminal(int(stdin.Fd()))
	columns, rows := 80, 24
	if w, h, err := term.GetSize(int(stdout.Fd())); err == nil {
		columns, rows = w, h
	}
	termName := os.Getenv("TERM")
	if termName == "" {
		termName = "xterm-256color"
	}
	var command string
	if len(argv) == 0 {
		if !terminal {
			return 1, ui.WithHelp(errors.New("caspian shell needs a terminal"),
				"run a command with `caspian shell <name> -- <command>`")
		}
		command = fmt.Sprintf("%s %d %d %s", protocol.CommandShell, columns, rows, termName)
	} else {
		encoded, err := json.Marshal(argv)
		if err != nil {
			return 1, err
		}
		tty := "0"
		if terminal {
			tty = "1"
		}
		command = fmt.Sprintf("%s %s %d %d %s %s", protocol.CommandExec, tty, columns, rows, termName,
			base64.StdEncoding.EncodeToString(encoded))
	}
	// The shell is a connection to the instance, which starts it when it is stopped.
	held, err := m.Connect(ctx, id, KindShell)
	if err != nil {
		return 1, err
	}
	defer func() { _ = held.Close() }()
	conn, reader, err := m.control(id, command, true)
	if err != nil {
		return 1, err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	frames := &hostFrames{w: conn}
	if terminal {
		state, err := term.MakeRaw(int(stdin.Fd()))
		if err != nil {
			return 1, err
		}
		defer func() { _ = term.Restore(int(stdin.Fd()), state) }()
		stop := followWindowSize(stdout, frames)
		defer stop()
	}
	go sendInput(stdin, frames, terminal)
	for {
		kind, payload, err := protocol.ReadFrame(reader)
		if err != nil {
			return 1, fmt.Errorf("the session ended unexpectedly: %w", err)
		}
		switch kind {
		case protocol.FrameData:
			_, _ = stdout.Write(payload)
		case protocol.FrameStderr:
			_, _ = stderr.Write(payload)
		case protocol.FrameExit:
			return protocol.ParseExit(payload), nil
		}
	}
}

// hostFrames writes frames from several goroutines, one at a time.
type hostFrames struct {
	lock sync.Mutex
	w    io.Writer
}

// write sends one frame.
func (f *hostFrames) write(kind byte, payload []byte) error {
	f.lock.Lock()
	defer f.lock.Unlock()
	return protocol.WriteFrame(f.w, kind, payload)
}

// sendInput sends standard input as data frames; without a terminal, its
// end is sent too, so a command reading it finishes.
func sendInput(stdin *os.File, frames *hostFrames, terminal bool) {
	buf := make([]byte, 32*1024)
	for {
		n, err := stdin.Read(buf)
		if n > 0 && frames.write(protocol.FrameData, buf[:n]) != nil {
			return
		}
		if err != nil {
			if !terminal {
				_ = frames.write(protocol.FrameEOF, nil)
			}
			return
		}
	}
}

// followWindowSize sends the terminal's size whenever it changes, and
// returns a function that stops.
func followWindowSize(stdout *os.File, frames *hostFrames) func() {
	changes := make(chan os.Signal, 1)
	signal.Notify(changes, syscall.SIGWINCH)
	go func() {
		for range changes {
			if w, h, err := term.GetSize(int(stdout.Fd())); err == nil {
				_ = frames.write(protocol.FrameResize, protocol.ResizePayload(uint16(w), uint16(h)))
			}
		}
	}()
	return func() { signal.Stop(changes); close(changes) }
}

// Processes returns the processes of a running instance.
func (m Manager) Processes(id ID) ([]protocol.Process, error) {
	conn, reader, err := m.control(id, protocol.CommandPS, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	var list []protocol.Process
	_ = conn.SetReadDeadline(time.Now().Add(protocol.AnswerTimeout))
	return list, json.NewDecoder(io.LimitReader(reader, maxGuestJSON)).Decode(&list)
}

// Logs writes the end of a running or stopped instance's logs: the guest's
// console, the hypervisor's, the host process's, and the services' lines of
// the connection log.
func (m Manager) Logs(id ID, w io.Writer, lines int) error {
	d := m.dirs(id)
	if found, err := exists(d); err != nil || !found {
		return errors.Join(err, fmt.Errorf("there is no instance %s", id))
	}
	for _, log := range []struct{ title, path string }{
		{"caspian-init (the VM's console)", filepath.Join(d.Run, "console.log")},
		{"cloud-hypervisor", filepath.Join(d.Run, "cloud-hypervisor.log")},
		{"host process (network and services)", filepath.Join(d.Run, hostLogFile)},
		{"memory balance", filepath.Join(d.Run, scheduler.LogFile)},
	} {
		data, err := os.ReadFile(log.path)
		// The balance writes its log only when the instance held more than it was given.
		if errors.Is(err, fs.ErrNotExist) && filepath.Base(log.path) == scheduler.LogFile {
			continue
		}
		_, _ = fmt.Fprintf(w, "== %s: %s\n", log.title, log.path)
		if err != nil {
			_, _ = fmt.Fprintf(w, "(%v)\n", err)
			continue
		}
		// The console and the logs hold text from the VM: no escape sequences
		// reach the terminal.
		all := strings.Split(strings.TrimRight(ui.Clean(string(data)), "\n"), "\n")
		_, _ = fmt.Fprintln(w, strings.Join(all[max(len(all)-lines, 0):], "\n"))
	}
	// A boot that failed left its logs apart, where a later start does not write.
	kept := filepath.Join(d.Run, failedBootDir)
	if info, err := os.Stat(kept); err == nil && info.IsDir() {
		_, _ = fmt.Fprintf(w, "== the last boot that failed: its logs are in %s\n", kept)
	}
	_, _ = fmt.Fprintln(w, "== services (from the connection log)")
	data, _ := os.ReadFile(filepath.Join(d.State, netLogFile))
	var services []string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, `"kind":"service"`) {
			services = append(services, line)
		}
	}
	_, _ = fmt.Fprintln(w, ui.Clean(strings.Join(services[max(len(services)-lines, 0):], "\n")))
	return nil
}
