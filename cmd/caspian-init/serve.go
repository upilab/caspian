//go:build linux

// What process 1 does once the VM is up.
//
// Each service runs on its own; one that fails prints its error and the VM keeps running, so the
// console stays available.
//
// Key responsibilities:
//
//   - Services: SSH over vsock, the network stub, and the control channel's commands.
//   - Forwarding: a forwarded port's connection from the host to a port on the guest's loopback interface.
//   - Reaping: waits for every child that exits, as every init must, and hands the exit status of
//     a session's command to that session.

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"caspian/internal/protocol"
)

// serve runs the guest's services and never returns. If one of them fails,
// the error is printed and the VM keeps running, so the console stays
// available for diagnosis. It calls ready once the control channel and SSH take
// connections.
func serve(ready func()) {
	// The two ports that the host connects to listen before anything is accepted.
	control, controlErr := listenVsock(protocol.PortControl)
	ssh, sshErr := listenVsock(protocol.PortSSH)
	accept := func(fd int, err error, port uint32, handle func(*os.File)) func() error {
		return func() error {
			if err != nil {
				return err
			}
			return acceptVsock(fd, port, handle)
		}
	}
	services := map[string]func() error{
		"SSH over vsock":   accept(ssh, sshErr, protocol.PortSSH, forwardToSSHD),
		"TCP network stub": serveTCPStub,
		"DNS network stub": serveDNSStub,
		"control channel":  accept(control, controlErr, protocol.PortControl, handleControl),
	}
	for name, service := range services {
		go func() {
			if err := service(); err != nil {
				logf("%s stopped: %v", name, err)
			}
		}()
	}
	waitForSSHD()
	ready()
	reapChildren()
}

// sshdWait is how long the ready message waits for sshd to listen.
const sshdWait = 10 * time.Second

// waitForSSHD waits until sshd listens on its port, which it does a moment after it started. A
// sshd that does not listen in time is not waited for: the guest reports ready, and the SSH
// session that fails says more than a boot that hangs.
func waitForSSHD() {
	for deadline := time.Now().Add(sshdWait); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if listens("/proc/net/tcp", 22) || listens("/proc/net/tcp6", 22) {
			return
		}
	}
	logf("sshd does not listen on port 22 after %s", sshdWait)
}

// listens reports whether a socket listens on a TCP port, from the kernel's table of TCP sockets
// (/proc/net/tcp or tcp6): its local address ends in the port in hexadecimal, and its state is
// 0A, listening.
func listens(table string, port int) bool {
	data, err := os.ReadFile(table)
	if err != nil {
		return false
	}
	suffix := fmt.Sprintf(":%04X", port)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 3 && strings.HasSuffix(fields[1], suffix) && fields[3] == "0A" {
			return true
		}
	}
	return false
}

// watched are the processes whose exit a session waits for: the reaper
// hands their status over instead of dropping it.
var watched = struct {
	sync.Mutex
	exits map[int]chan unix.WaitStatus
}{exits: map[int]chan unix.WaitStatus{}}

// startWatched starts cmd and returns the channel that receives its exit
// status. The lock keeps the reaper from reaping it before it is registered.
func startWatched(cmd *exec.Cmd) (<-chan unix.WaitStatus, error) {
	watched.Lock()
	defer watched.Unlock()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exit := make(chan unix.WaitStatus, 1)
	watched.exits[cmd.Process.Pid] = exit
	return exit, nil
}

// reapChildren waits for every child process that exits, so none of them
// remains a zombie, and hands the status of watched ones to their session.
// It never returns.
func reapChildren() {
	signals := make(chan os.Signal, 16)
	signal.Notify(signals, unix.SIGCHLD)
	for range signals {
		for {
			var status unix.WaitStatus
			watched.Lock()
			pid, err := unix.Wait4(-1, &status, unix.WNOHANG, nil)
			if err == nil && pid > 0 {
				if exit, ok := watched.exits[pid]; ok {
					exit <- status
					delete(watched.exits, pid)
				}
			}
			watched.Unlock()
			if err != nil || pid <= 0 {
				break
			}
		}
	}
}

// handleControl answers one command of the host on the control channel.
func handleControl(conn *os.File) {
	defer func() { _ = conn.Close() }()
	reader := protocol.NewCommandReader(conn)
	command, err := protocol.ReadCommand(reader)
	if err != nil {
		logf("control channel: %v", err)
		return
	}
	verb, rest, _ := strings.Cut(command, " ")
	switch verb {
	case protocol.CommandPowerOff:
		logf("powering off, as the host asked")
		_, _ = conn.WriteString("OK\n")
		_ = conn.Close()
		powerOff()
	case protocol.CommandForward:
		forwardPort(conn, reader, rest)
	case protocol.CommandShell:
		handleShell(conn, reader, strings.Fields(rest))
	case protocol.CommandExec:
		handleExec(conn, reader, strings.Fields(rest))
	case protocol.CommandPS:
		_ = json.NewEncoder(conn).Encode(processes())
	case protocol.CommandStats:
		_ = json.NewEncoder(conn).Encode(stats())
	default:
		logf("control channel: unknown command %q", command)
		_, _ = conn.WriteString("ERROR unknown command\n")
	}
}

// forwardPort connects a forwarded port's connection from the host to a port on the
// guest's loopback interface: "OK", then the data both ways.
func forwardPort(conn *os.File, reader *bufio.Reader, port string) {
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		_, _ = conn.WriteString("ERROR not a port\n")
		return
	}
	local, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		_, _ = conn.WriteString("ERROR nothing listens on port " + port + " in the VM\n")
		return
	}
	defer func() { _ = local.Close() }()
	if _, err := conn.WriteString("OK\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(local, reader)
		_ = local.(*net.TCPConn).CloseWrite()
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(conn, local)
		_ = unix.Shutdown(int(conn.Fd()), unix.SHUT_WR)
		done <- struct{}{}
	}()
	<-done
	<-done
}
