//go:build linux

// The network stub.
//
// It accepts the connections and DNS queries that nftables redirects to it, and hands each one to
// the host over vsock, together with the address the program originally asked for. Data goes
// both ways, with each end-of-stream passed on as a half-close.
//
// Key responsibilities:
//
//   - TCP: accepts the redirected connections on 127.0.0.1 and sends each one to the host with a
//     header that holds its original destination (SO_ORIGINAL_DST), then copies the data.
//   - DNS: sends each redirected UDP query to the host on a connection of its own, and returns
//     the host's response to the program that asked.
//   - Host connection: opens a vsock connection to a port on the host; the guest's other messages
//     to the host use it too.

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"

	"golang.org/x/sys/unix"

	"caspian/internal/protocol"
)

// soOriginalDst is SO_ORIGINAL_DST from linux/netfilter_ipv4.h: it returns the
// destination a connection had before it was redirected.
const soOriginalDst = 80

// serveTCPStub accepts the redirected TCP connections and forwards each one
// to the host. It only returns on error.
func serveTCPStub() error {
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", stubTCPPort))
	if err != nil {
		return err
	}
	for {
		conn, err := listener.Accept()
		if err != nil {
			if acceptAgain(err) {
				continue
			}
			return err
		}
		go forwardTCP(conn.(*net.TCPConn))
	}
}

// forwardTCP passes one connection to the host: a header with the original
// destination, then the data both ways.
func forwardTCP(conn *net.TCPConn) {
	defer func() { _ = conn.Close() }()
	dst, err := originalDst(conn)
	if err != nil {
		logf("network stub: %v", err)
		return
	}
	host, err := dialHost(protocol.PortTCP)
	if err != nil {
		logf("network stub: %v", err)
		return
	}
	defer func() { _ = host.Close() }()
	if err := protocol.WriteTCPHeader(host, dst); err != nil {
		return
	}
	copyBothWays(conn, host)
}

// originalDst reads where a redirected connection was going.
func originalDst(conn *net.TCPConn) (netip.AddrPort, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return netip.AddrPort{}, err
	}
	var dst netip.AddrPort
	var sockErr error
	err = raw.Control(func(fd uintptr) {
		// sockaddr_in is 16 bytes, like ipv6_mreq, so this getsockopt helper
		// fits: family (2), port (2, big-endian), address (4), padding (8).
		var mreq *unix.IPv6Mreq
		mreq, sockErr = unix.GetsockoptIPv6Mreq(int(fd), unix.SOL_IP, soOriginalDst)
		if sockErr != nil {
			return
		}
		raw := mreq.Multiaddr
		addr := netip.AddrFrom4([4]byte{raw[4], raw[5], raw[6], raw[7]})
		dst = netip.AddrPortFrom(addr, binary.BigEndian.Uint16(raw[2:4]))
	})
	if err != nil {
		return netip.AddrPort{}, err
	}
	if sockErr != nil {
		return netip.AddrPort{}, fmt.Errorf("SO_ORIGINAL_DST: %w", sockErr)
	}
	return dst, nil
}

// serveDNSStub answers the redirected DNS queries by passing each one to the
// host. It only returns on error.
func serveDNSStub() error {
	conn, err := net.ListenPacket("udp", fmt.Sprintf("127.0.0.1:%d", stubDNSPort))
	if err != nil {
		return err
	}
	for {
		buf := make([]byte, 65535)
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			return err
		}
		go func(query []byte) {
			response, err := askHost(query)
			if err != nil {
				logf("DNS stub: %v", err)
				return
			}
			_, _ = conn.WriteTo(response, from)
		}(buf[:n])
	}
}

// askHost sends one DNS query to the host and returns its response.
func askHost(query []byte) ([]byte, error) {
	host, err := dialHost(protocol.PortDNS)
	if err != nil {
		return nil, err
	}
	defer func() { _ = host.Close() }()
	if err := protocol.WriteDNSMessage(host, query); err != nil {
		return nil, err
	}
	return protocol.ReadDNSMessage(host)
}

// dialTries is how many times dialHost tries a connect that signals interrupt.
const dialTries = 100

// dialHost opens a vsock connection to a port of the instance's host process. A signal that
// arrives during the connect interrupts it (EINTR), and the kernel drops the attempt, because a
// vsock connect has a timeout: dialHost then tries again, with a new socket. The signal is the Go
// runtime's own, which it sends to a thread to give another goroutine its turn (SIGURG); it
// reaches about one connect in 1800.
func dialHost(port uint32) (*os.File, error) {
	var conn *os.File
	var err error
	for range dialTries {
		conn, err = dialHostOnce(port)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	return conn, err
}

// dialHostOnce tries one vsock connection to a port of the instance's host process.
func dialHostOnce(port uint32) (*os.File, error) {
	fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("vsock socket: %w", err)
	}
	if err := unix.Connect(fd, &unix.SockaddrVM{CID: protocol.HostCID, Port: port}); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("vsock connect to host port %d: %w", port, err)
	}
	return os.NewFile(uintptr(fd), "vsock"), nil
}

// copyBothWays copies data between a TCP connection and a vsock connection
// until both directions end, passing each end-of-stream on as a half-close.
func copyBothWays(conn *net.TCPConn, host *os.File) {
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(host, conn)
		shutdownWrite(host)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(conn, host)
		_ = conn.CloseWrite()
		done <- struct{}{}
	}()
	<-done
	<-done
}

// shutdownWrite closes the sending side of a vsock connection.
func shutdownWrite(f *os.File) {
	if raw, err := f.SyscallConn(); err == nil {
		_ = raw.Control(func(fd uintptr) { _ = unix.Shutdown(int(fd), unix.SHUT_WR) })
	}
}
