//go:build linux

// `caspian shell` inside the guest.
//
// The control channel's SHELL starts dev's login shell on a pseudo-terminal, and EXEC runs a
// command, both as dev in /work with a login environment. Frames carry the data, the host's
// window size and the exit code.
//
// Key responsibilities:
//
//   - Account: the dev user, its groups and its login environment, /etc/environment included.
//   - Terminal: a pseudo-terminal owned by dev, with a terminal type the image describes, or
//     xterm-256color.
//   - Relay: output as frames, the host's data and window sizes into the command, then its exit
//     code; without a terminal, standard output and error apart.

package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"caspian/internal/protocol"
)

// frameWriter writes frames from several goroutines, one at a time.
type frameWriter struct {
	lock sync.Mutex
	w    io.Writer
}

// write sends one frame.
func (f *frameWriter) write(kind byte, payload []byte) error {
	f.lock.Lock()
	defer f.lock.Unlock()
	return protocol.WriteFrame(f.w, kind, payload)
}

// account is what a session needs of the dev user.
type account struct {
	uid, gid int
	groups   []uint32
	home     string
	shell    string
}

// devAccount reads the dev user from /etc/passwd and /etc/group.
func devAccount() (account, error) {
	passwd, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return account{}, err
	}
	for _, line := range strings.Split(string(passwd), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) < 7 || fields[0] != devUser {
			continue
		}
		uid, err1 := strconv.Atoi(fields[2])
		gid, err2 := strconv.Atoi(fields[3])
		if err1 != nil || err2 != nil {
			return account{}, fmt.Errorf("/etc/passwd: bad IDs for %s", devUser)
		}
		a := account{uid: uid, gid: gid, home: fields[5], shell: fields[6]}
		a.groups = supplementaryGroups()
		return a, nil
	}
	return account{}, fmt.Errorf("the image has no user %s", devUser)
}

// supplementaryGroups returns the IDs of the groups that list dev.
func supplementaryGroups() []uint32 {
	data, _ := os.ReadFile("/etc/group")
	var groups []uint32
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) < 4 {
			continue
		}
		for _, member := range strings.Split(fields[3], ",") {
			if member == devUser {
				if gid, err := strconv.ParseUint(fields[2], 10, 32); err == nil {
					groups = append(groups, uint32(gid))
				}
			}
		}
	}
	return groups
}

// workFolder is where developers and agents work, and where they start.
const workFolder = "/work"

// startFolder returns /work, or the home when /work is missing.
func startFolder(home string) string {
	if info, err := os.Stat(workFolder); err == nil && info.IsDir() {
		return workFolder
	}
	return home
}

// fallbackTerm is the terminal type used when the image does not describe
// the developer's: every image with ncurses' base descriptions has it.
const fallbackTerm = "xterm-256color"

// terminfoDirs are where an image keeps its terminal descriptions.
var terminfoDirs = []string{"/etc/terminfo", "/lib/terminfo", "/usr/share/terminfo", "/usr/lib/terminfo"}

// usableTerm returns term when the image describes it, else fallbackTerm, so
// that full-screen programs start from any terminal, such as kitty's
// (xterm-kitty), which images seldom describe.
func usableTerm(term string) string {
	if term == "" || strings.ContainsAny(term, "/.") {
		return fallbackTerm
	}
	for _, dir := range terminfoDirs {
		// Descriptions live under their first letter, or its hex code.
		for _, sub := range []string{term[:1], fmt.Sprintf("%x", term[0])} {
			if _, err := os.Stat(filepath.Join(dir, sub, term)); err == nil {
				return term
			}
		}
	}
	return fallbackTerm
}

// loginEnvironment is dev's environment: the usual login variables and the
// lines of /etc/environment, where Caspian writes the services' variables.
func loginEnvironment(a account, term string) []string {
	env := []string{
		"HOME=" + a.home, "USER=" + devUser, "LOGNAME=" + devUser, "SHELL=" + a.shell,
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "TERM=" + usableTerm(term), "LANG=C.UTF-8",
		"XDG_RUNTIME_DIR=" + runtimeDir(a.uid),
	}
	data, _ := os.ReadFile(environment)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		name, value, _ := strings.Cut(line, "=")
		env = append(env, name+"="+strings.Trim(value, `"'`))
	}
	return env
}

// devCommand returns a command that runs as dev in a login shell, so the
// profile adds ~/.local/bin and the like to PATH.
func devCommand(a account, term, script string, args ...string) *exec.Cmd {
	return devShell(a, term, append([]string{"-l", "-c", script, "caspian-shell"}, args...)...)
}

// devShell returns dev's shell with args, as dev, in /work, where developers
// and agents work.
func devShell(a account, term string, args ...string) *exec.Cmd {
	cmd := exec.Command(a.shell, args...)
	cmd.Dir = startFolder(a.home)
	cmd.Env = loginEnvironment(a, term)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:     true,
		Credential: &syscall.Credential{Uid: uint32(a.uid), Gid: uint32(a.gid), Groups: a.groups},
	}
	return cmd
}

// handleShell serves SHELL <columns> <rows> <TERM>: dev's interactive login
// shell. It ends with the connection, as an SSH session does; what should
// outlive it runs in a terminal multiplexer the image provides.
func handleShell(conn *os.File, reader *bufio.Reader, fields []string) {
	if len(fields) != 3 {
		_, _ = conn.WriteString("ERROR usage: SHELL <columns> <rows> <TERM>\n")
		return
	}
	a, err := devAccount()
	if err != nil {
		_, _ = conn.WriteString("ERROR " + err.Error() + "\n")
		return
	}
	columns, rows := parseSize(fields[0], fields[1])
	runOnTerminal(conn, reader, devShell(a, fields[2], "-l"), a, columns, rows)
}

// handleExec serves EXEC <terminal> <columns> <rows> <TERM> <argv>.
func handleExec(conn *os.File, reader *bufio.Reader, fields []string) {
	if len(fields) != 5 {
		_, _ = conn.WriteString("ERROR usage: EXEC <terminal> <columns> <rows> <TERM> <argv>\n")
		return
	}
	var argv []string
	data, err := base64.StdEncoding.DecodeString(fields[4])
	if err == nil {
		err = json.Unmarshal(data, &argv)
	}
	if err != nil || len(argv) == 0 {
		_, _ = conn.WriteString("ERROR bad command\n")
		return
	}
	a, err := devAccount()
	if err != nil {
		_, _ = conn.WriteString("ERROR " + err.Error() + "\n")
		return
	}
	cmd := devCommand(a, fields[3], `exec "$@"`, argv...)
	if fields[0] == "1" {
		columns, rows := parseSize(fields[1], fields[2])
		runOnTerminal(conn, reader, cmd, a, columns, rows)
		return
	}
	runWithPipes(conn, reader, cmd)
}

// parseSize reads a window size, with 80x24 for anything unreadable.
func parseSize(columns, rows string) (uint16, uint16) {
	c, err1 := strconv.ParseUint(columns, 10, 16)
	r, err2 := strconv.ParseUint(rows, 10, 16)
	if err1 != nil || err2 != nil || c == 0 || r == 0 {
		return 80, 24
	}
	return uint16(c), uint16(r)
}

// openPTY opens a new pseudo-terminal pair, the terminal side owned by dev.
func openPTY(a account, columns, rows uint16) (master, terminal *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("unlock the terminal: %w", err)
	}
	n, err := unix.IoctlGetUint32(fd, unix.TIOCGPTN)
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	path := "/dev/pts/" + strconv.Itoa(int(n))
	terminal, err = os.OpenFile(path, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	_ = unix.Fchown(int(terminal.Fd()), a.uid, -1)
	_ = unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Col: columns, Row: rows})
	return master, terminal, nil
}

// runOnTerminal runs cmd on a new pseudo-terminal and relays it: its output
// as data frames, the host's data and window sizes into it, then its exit code.
func runOnTerminal(conn *os.File, reader *bufio.Reader, cmd *exec.Cmd, a account, columns, rows uint16) {
	master, terminal, err := openPTY(a, columns, rows)
	if err != nil {
		_, _ = conn.WriteString("ERROR " + err.Error() + "\n")
		return
	}
	defer func() { _ = master.Close() }()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = terminal, terminal, terminal
	cmd.SysProcAttr.Setctty = true
	cmd.SysProcAttr.Ctty = 0
	exited, err := startWatched(cmd)
	_ = terminal.Close()
	if err != nil {
		_, _ = conn.WriteString("ERROR " + err.Error() + "\n")
		return
	}
	_, _ = conn.WriteString("OK\n")
	frames := &frameWriter{w: conn}
	output := make(chan struct{})
	go func() {
		relay(master, frames, protocol.FrameData)
		close(output)
	}()
	go func() {
		for {
			kind, payload, err := protocol.ReadFrame(reader)
			if err != nil {
				return
			}
			switch kind {
			case protocol.FrameData:
				_, _ = master.Write(payload)
			case protocol.FrameResize:
				if c, r, ok := protocol.ParseResize(payload); ok {
					_ = unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: c, Row: r})
				}
			}
		}
	}()
	code := exitCode(<-exited)
	// The rest of the output arrives until the terminal closes; a process
	// left behind may hold it open, so the wait is short.
	select {
	case <-output:
	case <-time.After(500 * time.Millisecond):
	}
	_ = frames.write(protocol.FrameExit, protocol.ExitPayload(code))
}

// runWithPipes runs cmd without a terminal: its standard output and error as
// separate frames, the host's data into its standard input until the host's
// input ends, then its exit code.
func runWithPipes(conn *os.File, reader *bufio.Reader, cmd *exec.Cmd) {
	stdin, err1 := cmd.StdinPipe()
	stdout, err2 := cmd.StdoutPipe()
	stderr, err3 := cmd.StderrPipe()
	if err := errors.Join(err1, err2, err3); err != nil {
		_, _ = conn.WriteString("ERROR " + err.Error() + "\n")
		return
	}
	exited, err := startWatched(cmd)
	if err != nil {
		_, _ = conn.WriteString("ERROR " + err.Error() + "\n")
		return
	}
	_, _ = conn.WriteString("OK\n")
	frames := &frameWriter{w: conn}
	var outputs sync.WaitGroup
	outputs.Add(2)
	go func() { relay(stdout, frames, protocol.FrameData); outputs.Done() }()
	go func() { relay(stderr, frames, protocol.FrameStderr); outputs.Done() }()
	go func() {
		defer func() { _ = stdin.Close() }()
		for {
			kind, payload, err := protocol.ReadFrame(reader)
			if err != nil || kind == protocol.FrameEOF {
				return
			}
			if kind == protocol.FrameData {
				if _, err := stdin.Write(payload); err != nil {
					return
				}
			}
		}
	}()
	outputs.Wait()
	_ = stdout.Close()
	_ = stderr.Close()
	_ = frames.write(protocol.FrameExit, protocol.ExitPayload(exitCode(<-exited)))
}

// relay copies a reader to frames of one kind until it ends.
func relay(r io.Reader, frames *frameWriter, kind byte) {
	buf := make([]byte, 32*1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if frames.write(kind, buf[:n]) != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// exitCode turns a wait status into an exit code, 128 + the signal for a
// process that was killed, as shells do.
func exitCode(status unix.WaitStatus) int {
	if status.Signaled() {
		return 128 + int(status.Signal())
	}
	return status.ExitStatus()
}
