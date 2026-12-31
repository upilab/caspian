// Serving one sandbox's network.
//
// [Handler.Serve] handles the connections the guest opens on its TCP and DNS ports until their
// listeners close; the builder VM and the instances' host processes use the same code.
// [HostResolver] finds the host's resolver, which the guest's DNS queries go to.
//
// Key responsibilities:
//
//   - Serving: [Handler.Serve] accepts the connections of the TCP and DNS listeners and handles
//     each one in its own goroutine, until both listeners close.
//   - Resolver: [HostResolver] returns the first nameserver of a resolv.conf file, as host:53.

package network

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
)

// Serve hands every connection on tcp to h.ServeTCP and every connection on
// dns to h.ServeDNS, and returns when both listeners are closed.
func (h *Handler) Serve(tcp, dns net.Listener) {
	var wg sync.WaitGroup
	for _, pair := range []struct {
		listener net.Listener
		serve    func(net.Conn)
	}{{tcp, h.ServeTCP}, {dns, h.ServeDNS}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				conn, err := pair.listener.Accept()
				if err != nil {
					return
				}
				go pair.serve(conn)
			}
		}()
	}
	wg.Wait()
}

// HostResolver returns the first nameserver of a resolv.conf file as
// host:53: the host's own resolver, which the guest's DNS queries go to.
func HostResolver(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && fields[0] == "nameserver" {
			return net.JoinHostPort(fields[1], "53"), nil
		}
	}
	return "", fmt.Errorf("%s names no nameserver", path)
}
