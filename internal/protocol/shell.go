// Shell sessions and observations over the control channel.
//
// `caspian shell` asks the guest for a login shell or a command, then both sides exchange
// frames: the terminal's data, the host's standard input, window sizes, and finally the exit
// code.
//
// Key responsibilities:
//
//   - Sessions: the frames that follow the guest's "OK" to [CommandShell] and [CommandExec].
//   - Observations: the answers to [CommandPS] and [CommandStats], [Process] for `caspian status
//     <name>` and [GuestStats] for `caspian status` and the memory balance.

package protocol

import (
	"encoding/binary"
	"fmt"
	"io"
)

// Frame types.
const (
	FrameData   byte = 'd' // the terminal's output, a command's standard output, or the host's input
	FrameStderr byte = 'e' // a command's standard error, when it has no terminal
	FrameResize byte = 'r' // the host's window size: two uint16, columns and rows
	FrameEOF    byte = 'z' // the host's standard input ended
	FrameExit   byte = 'x' // the session ended: one int32, the exit code
)

// maxFrame bounds a frame's payload.
const maxFrame = 1 << 20

// WriteFrame writes one frame: its type, the payload's length and the payload.
func WriteFrame(w io.Writer, kind byte, payload []byte) error {
	header := make([]byte, 5)
	header[0] = kind
	binary.BigEndian.PutUint32(header[1:], uint32(len(payload)))
	if _, err := w.Write(append(header, payload...)); err != nil {
		return err
	}
	return nil
}

// ReadFrame reads one frame.
func ReadFrame(r io.Reader) (byte, []byte, error) {
	header := make([]byte, 5)
	if _, err := io.ReadFull(r, header); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(header[1:])
	if size > maxFrame {
		return 0, nil, fmt.Errorf("frame of %d bytes", size)
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return header[0], payload, nil
}

// ResizePayload encodes a window size.
func ResizePayload(columns, rows uint16) []byte {
	payload := make([]byte, 4)
	binary.BigEndian.PutUint16(payload, columns)
	binary.BigEndian.PutUint16(payload[2:], rows)
	return payload
}

// ParseResize decodes a window size.
func ParseResize(payload []byte) (columns, rows uint16, ok bool) {
	if len(payload) != 4 {
		return 0, 0, false
	}
	return binary.BigEndian.Uint16(payload), binary.BigEndian.Uint16(payload[2:]), true
}

// ExitPayload encodes an exit code.
func ExitPayload(code int) []byte {
	return binary.BigEndian.AppendUint32(nil, uint32(int32(code)))
}

// ParseExit decodes an exit code.
func ParseExit(payload []byte) int {
	if len(payload) != 4 {
		return -1
	}
	return int(int32(binary.BigEndian.Uint32(payload)))
}

// Process is one process of the guest, for `caspian status <name>`.
type Process struct {
	PID     int    `json:"pid"`
	User    string `json:"user"`
	RSS     int64  `json:"rss"`      // resident memory in bytes
	CPU     int64  `json:"cpu_ms"`   // CPU time used, in milliseconds
	Started int64  `json:"start_ms"` // when it started, in milliseconds since boot
	Command string `json:"command"`
}

// GuestStats is a sample of the guest's resources, for `caspian status` and the memory balance.
type GuestStats struct {
	// Load is /proc/loadavg's averages of the last 1, 5 and 15 minutes: the programs that run
	// or wait for a CPU or for the disk.
	Load [3]float64 `json:"load"`
	// MemoryTotal is the guest's total memory in bytes: the recommended memory, less what its
	// kernel keeps for itself. MemoryUsed is what the guest occupies: its programs and its
	// kernel, without the file cache and without the balloon. MemoryBalloon is what the balloon
	// holds, which the guest's own total counts as used. MemorySwap is what the guest moved to its
	// swap for lack of memory.
	MemoryTotal   int64 `json:"memory_total"`
	MemoryUsed    int64 `json:"memory_used"`
	MemoryBalloon int64 `json:"memory_balloon,omitempty"`
	MemorySwap    int64 `json:"memory_swap,omitempty"`
	// Disks maps a mount point (/, /work) to its used and total bytes.
	Disks map[string][2]int64 `json:"disks"`
}
