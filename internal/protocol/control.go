// The instance's control channel between the host and caspian-init.
//
// The guest tells the host when it is ready, and the host asks the guest to act through one
// command per connection on the guest's control port.
//
// Key responsibilities:
//
//   - Readiness: [GuestReady], the guest's version, the [Version] of the protocol it speaks and
//     the instance's SSH host key.
//   - Commands: the ports, every command the host can send (POWEROFF, FORWARD, SHELL, EXEC, PS
//     and STATS), and command and answer lines, each bounded and the answer awaited for
//     [AnswerTimeout] at most, so a guest cannot make the host read or wait without end.
//   - Forwarding: [CommandForward] pipes a connection to a TCP port of the guest's loopback
//     interface, for the instance's ports.

package protocol

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"time"

	"caspian/internal/notices"
)

// Ports of the control channel.
const (
	// PortReady is the host port the guest connects to once it has booted,
	// to send one JSON GuestReady.
	PortReady = 1027
	// PortControl is the guest port the host sends commands to.
	PortControl = 2000
	// PortSSH is the guest port that leads to the instance's sshd.
	PortSSH = 22
)

// Version is the version of the protocol between the caspian binary and
// caspian-init: the boot configuration, the ready message and the control
// channel's commands. A running instance keeps its guest until it restarts,
// also after Caspian is updated, so the guest reports the version it speaks
// and a caspian binary that speaks another refuses to send it commands.
// Raise it with any change that the other side's older version would
// misread.
const Version = 1

// GuestReady is what the guest tells the host once it has booted.
type GuestReady struct {
	// Protocol is the protocol version the guest speaks.
	Protocol int `json:"protocol"`
	// HostKey is the public half of the instance's SSH host key.
	HostKey string `json:"host_key"`
	// Notices are structured notices recorded by the guest during boot (such as
	// falling back to UTC when a time zone could not be applied), shown to the
	// developer when the instance starts.
	Notices []notices.Notice `json:"notices,omitempty"`
}

// Commands of the control channel, all of them. The host sends one per
// connection, as a line "<COMMAND> <arguments>"; the guest answers
// "ERROR <reason>" to one it cannot carry out, "ERROR unknown command" to
// any other.
const (
	// CommandPowerOff asks the guest to write its data to disk and power off.
	// The guest answers "OK".
	CommandPowerOff = "POWEROFF"
	// CommandForward asks the guest to connect to a TCP port on its loopback
	// interface and pipe the connection: "FORWARD <port>". The guest answers
	// "OK" before the data.
	CommandForward = "FORWARD"
	// CommandShell starts dev's login shell on a terminal:
	// "SHELL <columns> <rows> <TERM>". Frames follow the guest's "OK" (see
	// shell.go).
	CommandShell = "SHELL"
	// CommandExec runs a command as dev: "EXEC <terminal 0|1> <columns>
	// <rows> <TERM> <argv as base64 JSON>". Frames follow the guest's "OK".
	CommandExec = "EXEC"
	// CommandPS lists the guest's processes as one JSON array of Process.
	CommandPS = "PS"
	// CommandStats returns one JSON GuestStats.
	CommandStats = "STATS"
)

// WriteCommand sends a command line.
func WriteCommand(w io.Writer, command string) error {
	_, err := fmt.Fprintf(w, "%s\n", command)
	return err
}

// maxCommand bounds a command line, which can hold a whole command line of
// the user's, such as an agent's prompt, in base64.
const maxCommand = 256 << 10

// ReadCommand reads a command line.
func ReadCommand(r *bufio.Reader) (string, error) {
	line, err := r.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) || len(line) > maxCommand {
		return "", fmt.Errorf("command line longer than %d bytes", r.Size())
	}
	if err == nil {
		return string(line[:len(line)-1]), nil
	}
	return "", err
}

// maxAnswer bounds an answer line of the guest, such as "OK" or
// "ERROR <reason>": a guest cannot make the host or the CLI read without end.
const maxAnswer = 4 << 10

// AnswerTimeout is how long the host and the CLI wait for the guest's answer
// to a command, so a guest that never answers cannot block them.
const AnswerTimeout = 15 * time.Second

// ReadAnswer reads an answer line of at most maxAnswer bytes, with its
// newline, from a reader of the default size.
func ReadAnswer(r *bufio.Reader) (string, error) {
	line, err := r.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) || len(line) > maxAnswer {
		return "", fmt.Errorf("answer longer than %d bytes", maxAnswer)
	}
	return string(line), err
}

// NewCommandReader returns a reader whose buffer holds the longest command.
func NewCommandReader(r io.Reader) *bufio.Reader {
	return bufio.NewReaderSize(r, maxCommand)
}
