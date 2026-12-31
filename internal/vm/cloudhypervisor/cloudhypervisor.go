// Package cloudhypervisor is the Cloud Hypervisor backend of internal/vm.
//
// It starts one cloud-hypervisor process per sandbox with Caspian's kernel and initramfs, and
// gives each disk its role as the disk's serial.
//
// Key responsibilities:
//
//   - Start and stop: the command line of a [vm.Spec], the shared folders' virtiofsd first, and a
//     stop that sends SIGTERM, then kills the process if it does not end.
//   - Guest channel: hybrid vsock, where a connection the guest opens to host port P arrives on
//     the Unix socket <socket>_P, and the host dials guest ports with "CONNECT <port>".
//   - Other processes: [Backend.Attach] gives another process a sandbox it can dial, and whose
//     memory it can read and change.
//   - Memory: the balloon, set at the start and changed through Cloud Hypervisor's API socket
//     (memory.go).
package cloudhypervisor

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"caspian/internal/vm"
)

// guestCID is the guest's vsock context ID; every sandbox has its own vsock
// device, so all can use the same.
const guestCID = 3

// stopGrace is how long Stop waits after SIGTERM before it kills the process.
const stopGrace = 5 * time.Second

// Backend starts sandboxes with the given components.
type Backend struct {
	// Hypervisor is the cloud-hypervisor binary.
	Hypervisor string
	// Kernel and Initramfs are the guest's kernel and initramfs.
	Kernel    string
	Initramfs string
}

// sandbox is a running cloud-hypervisor process.
type sandbox struct {
	cmd    *exec.Cmd
	socket string
	// api is Cloud Hypervisor's API socket, for the sandbox's memory.
	api       api
	listeners map[uint32]net.Listener
	done      chan struct{}
	err       error
}

// Start listens on the spec's ports, then starts cloud-hypervisor. The
// sandbox stops when ctx is canceled.
func (b *Backend) Start(ctx context.Context, spec vm.Spec) (vm.Sandbox, error) {
	if err := os.MkdirAll(spec.RunDir, 0o700); err != nil {
		return nil, err
	}
	socket := filepath.Join(spec.RunDir, "vsock.sock")
	s := &sandbox{socket: socket, api: apiOf(spec.RunDir), listeners: map[uint32]net.Listener{},
		done: make(chan struct{})}
	for _, port := range spec.Ports {
		path := fmt.Sprintf("%s_%d", socket, port)
		_ = os.Remove(path)
		listener, err := net.Listen("unix", path)
		if err != nil {
			s.closeListeners()
			return nil, err
		}
		s.listeners[port] = listener
	}
	_ = os.Remove(socket)
	_ = os.Remove(s.api.socket)
	log, err := os.Create(filepath.Join(spec.RunDir, "cloud-hypervisor.log"))
	if err != nil {
		s.closeListeners()
		return nil, err
	}
	daemons, err := startVirtiofsd(ctx, spec)
	if err != nil {
		_ = log.Close()
		s.closeListeners()
		return nil, err
	}
	s.cmd = exec.Command(b.Hypervisor, b.arguments(spec, socket)...)
	s.cmd.Stdout, s.cmd.Stderr = log, log
	s.cmd.SysProcAttr = childAttributes()
	if err := s.cmd.Start(); err != nil {
		_ = log.Close()
		s.closeListeners()
		stopVirtiofsd(daemons)
		return nil, fmt.Errorf("start cloud-hypervisor: %w", err)
	}
	go func() {
		s.err = s.cmd.Wait()
		_ = log.Close()
		s.closeListeners()
		stopVirtiofsd(daemons)
		close(s.done)
	}()
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Stop()
		case <-s.done:
		}
	}()
	return s, nil
}

// arguments returns cloud-hypervisor's command line for a spec.
func (b *Backend) arguments(spec vm.Spec, socket string) []string {
	cmdline := "console=ttyS0 quiet"
	if spec.Builder {
		cmdline += " caspian.mode=builder"
	}
	memory := fmt.Sprintf("size=%dM", max(spec.Memory>>20, 256))
	if len(spec.Shares) > 0 {
		// virtiofsd reads and writes the guest's memory directly.
		memory += ",shared=on"
	}
	args := []string{
		"--kernel", b.Kernel,
		"--initramfs", b.Initramfs,
		"--cmdline", cmdline,
		"--cpus", fmt.Sprintf("boot=%d", max(spec.CPUs, 1)),
		"--memory", memory,
		"--vsock", fmt.Sprintf("cid=%d,socket=%s", guestCID, socket),
		// The guest reports the memory it frees, which goes back to the host. The balloon holds
		// the memory the sandbox is not given, and gives it back to a guest that would otherwise
		// kill a program for memory (deflate_on_oom).
		"--balloon", fmt.Sprintf("size=%d,deflate_on_oom=on,free_page_reporting=on", balloonAtBoot(spec)),
		"--api-socket", "path=" + apiOf(spec.RunDir).socket,
		"--serial", "file=" + filepath.Join(spec.RunDir, "console.log"),
		"--console", "off",
	}
	if len(spec.Disks) > 0 {
		args = append(args, "--disk")
		for _, d := range spec.Disks {
			// One queue per vCPU: with one, rewriting a big file in /work ran
			// at less than half the speed.
			disk := fmt.Sprintf("path=%s,image_type=raw,serial=%s,num_queues=%d", d.Path, d.Role,
				max(spec.CPUs, 1))
			if d.ReadOnly {
				disk += ",readonly=on"
			}
			args = append(args, disk)
		}
	}
	if len(spec.Shares) > 0 {
		args = append(args, "--fs")
		for _, share := range spec.Shares {
			args = append(args, fmt.Sprintf("tag=%s,socket=%s", share.Tag, shareSocket(spec.RunDir, share)))
		}
	}
	return args
}

// Listener returns the listener of a port of the spec.
func (s *sandbox) Listener(port uint32) net.Listener {
	return s.listeners[port]
}

// Dial connects to a port in the guest through the hybrid vsock socket:
// cloud-hypervisor answers "CONNECT <port>" with "OK <port>" when the guest
// accepts.
func (s *sandbox) Dial(port uint32) (net.Conn, error) {
	return dialGuest(s.socket, port)
}

// dialGuest connects to a guest port through a vsock socket.
func dialGuest(socket string, port uint32) (net.Conn, error) {
	conn, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprintf(conn, "CONNECT %d\n", port); err != nil {
		_ = conn.Close()
		return nil, err
	}
	// Read the answer byte by byte, so nothing after it is consumed.
	var answer []byte
	one := make([]byte, 1)
	for len(answer) < 64 {
		if _, err := conn.Read(one); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("guest port %d: %w", port, err)
		}
		if one[0] == '\n' {
			break
		}
		answer = append(answer, one[0])
	}
	if !strings.HasPrefix(string(answer), "OK ") {
		_ = conn.Close()
		return nil, fmt.Errorf("guest port %d: unexpected answer %q", port, answer)
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

// attached is a sandbox another process started: it can dial the guest, and read and change the
// sandbox's memory.
type attached struct {
	socket string
	api    api
}

// Attach returns a sandbox from its run folder, for another process.
func (b *Backend) Attach(runDir string) vm.Sandbox {
	return attached{socket: filepath.Join(runDir, "vsock.sock"), api: apiOf(runDir)}
}

// Memory returns the memory the sandbox has now and the memory it was given.
func (a attached) Memory() (has, given int64, err error) { return a.api.memory() }

// GiveMemory gives the sandbox this much of its recommended memory.
func (a attached) GiveMemory(bytes int64) error { return a.api.giveMemory(bytes) }

// Listener is not available to another process.
func (a attached) Listener(uint32) net.Listener { return nil }

// Dial connects to a port in the guest.
func (a attached) Dial(port uint32) (net.Conn, error) { return dialGuest(a.socket, port) }

// Wait is not available to another process; it returns at once.
func (a attached) Wait() error { return nil }

// Stop is not available to another process: the host process stops it.
func (a attached) Stop() error { return errors.New("only the instance's host process can stop it") }

// Memory returns the memory the sandbox has now and the memory it was given.
func (s *sandbox) Memory() (has, given int64, err error) { return s.api.memory() }

// GiveMemory gives the sandbox this much of its recommended memory.
func (s *sandbox) GiveMemory(bytes int64) error { return s.api.giveMemory(bytes) }

// Wait returns when cloud-hypervisor has exited. A guest that powered itself
// off is a normal end.
func (s *sandbox) Wait() error {
	<-s.done
	var exit *exec.ExitError
	if errors.As(s.err, &exit) && exit.ExitCode() == 0 {
		return nil
	}
	return s.err
}

// Stop asks cloud-hypervisor to end, kills it if it does not, and waits.
func (s *sandbox) Stop() error {
	select {
	case <-s.done:
		return nil
	default:
	}
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-s.done:
	case <-time.After(stopGrace):
		_ = s.cmd.Process.Kill()
		<-s.done
	}
	return nil
}

// closeListeners closes the port listeners.
func (s *sandbox) closeListeners() {
	for _, l := range s.listeners {
		_ = l.Close()
	}
}
