//go:build linux

// The host process's services and port forwards.
//
// Each instance start gets an authority of its own for the service hosts.
//
// Key responsibilities:
//
//   - Services: each entry's http with its secret read from its file on the host, and its
//     placeholder handed to the VM by the entries' env and git.
//   - Variables and Git: what the services hand the VM, from internal/services/env and git.
//   - Ports: the entries' ports forwarded from 127.0.0.1 on the host to the VM, listening before the VM
//     starts so a taken port stops `caspian start`.

package instance

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"caspian/internal/config"
	"caspian/internal/network"
	"caspian/internal/protocol"
	"caspian/internal/secrets"
	"caspian/internal/services/authority"
	"caspian/internal/services/env"
	"caspian/internal/services/git"
	httpservice "caspian/internal/services/http"
)

// addServices sets up the instance's services in the network handler and
// adds the guest's part to its configuration: the authority's certificate,
// the entries' variables with the services' placeholders, and Git's
// credentials.
func (h *host) addServices(handler *network.Handler, log *network.Logger, guest *protocol.GuestConfig) error {
	c := h.config
	store, err := secrets.ForProject(c)
	if err != nil {
		return err
	}
	guest.Env = map[string]string{}
	if err := env.Add(c.Env, store, guest.Env); err != nil {
		return err
	}
	if len(c.Services) == 0 {
		return nil
	}
	var hosts []string
	for _, s := range c.Services {
		for _, host := range s.Hosts {
			name, _ := splitHostPort(host)
			hosts = append(hosts, name)
		}
	}
	auth, err := authority.New(hosts)
	if err != nil {
		return err
	}
	guest.AuthorityPEM = string(auth.CertificatePEM())
	handler.Services = map[string]network.Service{}
	var proxies []*httpservice.Service
	for _, s := range c.Services {
		// The service's placeholder is its token's secret's, read now: a
		// changed placeholder takes effect at the next start, a changed value
		// at once.
		secret, _ := store.Find(secrets.ReferencedName(s.Token))
		token, err := store.Reader(secret.Name)
		if err != nil {
			return fmt.Errorf("service %s: %w", s.Name, err)
		}
		service, err := httpservice.New(httpservice.Config{
			Name: s.Name, Hosts: s.Hosts, Token: token, Headers: s.Headers,
			Allow: s.Allow, Block: s.Block, Placeholder: secret.Placeholder,
		}, auth, log)
		if err != nil {
			return err
		}
		// Git gets the placeholder from its credentials; tools that read a
		// variable get it from the entry's env.
		guest.GitCredentials = append(guest.GitCredentials, git.Credentials(s, secret.Placeholder)...)
		// An entry's git.user is the author in the repositories on its hosts.
		if user := gitUser(s); user != (protocol.GitUser{}) {
			guest.GitRemoteUsers = append(guest.GitRemoteUsers, protocol.GitRemoteUser{
				Remotes: git.Remotes(s), User: user})
		}
		for _, host := range s.Hosts {
			name, port := splitHostPort(host)
			handler.Services[network.ServiceKey(name, port)] = service
		}
		proxies = append(proxies, service)
	}
	httpservice.RefuseOthers(proxies)
	return nil
}

// gitAuthor returns the author of Git's commits in the VM: the
// configuration's user, in a project with a Git service. Caspian sets up Git
// for the entries with a git, so a project without one gets no author, and
// Git stays as the image has it.
func gitAuthor(c config.Config) protocol.GitUser {
	if !slices.ContainsFunc(c.Services, func(s config.HTTPService) bool { return s.Git != nil }) {
		return protocol.GitUser{}
	}
	return protocol.GitUser{Name: c.User.Name, Email: c.User.Email}
}

// gitUser returns the author that a service's entry sets for its own
// repositories (git.user), empty when it sets none.
func gitUser(s config.HTTPService) protocol.GitUser {
	if s.Git == nil {
		return protocol.GitUser{}
	}
	return protocol.GitUser{Name: s.Git.User.Name, Email: s.Git.User.Email}
}

// splitHostPort splits a service host into its name and port, 443 when it
// names none.
func splitHostPort(host string) (string, uint16) {
	name, portText, err := net.SplitHostPort(host)
	if err != nil {
		return strings.ToLower(host), 443
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return strings.ToLower(name), 443
	}
	return strings.ToLower(name), uint16(port)
}

// listenPorts listens on 127.0.0.1 for each of the entries' ports: on the pinned port,
// or a free one for "auto". It runs before the VM starts, so a taken port
// stops `caspian start` with the reason.
func (h *host) listenPorts() ([]PortMapping, []net.Listener, error) {
	var mappings []PortMapping
	var listeners []net.Listener
	for _, p := range h.config.Ports {
		listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p.HostPort)))
		if err != nil {
			for _, l := range listeners {
				_ = l.Close()
			}
			return nil, nil, fmt.Errorf("network.ports: %d: %w", p.Guest, err)
		}
		listeners = append(listeners, listener)
		mappings = append(mappings, PortMapping{Guest: p.Guest, Host: listener.Addr().(*net.TCPAddr).Port})
	}
	return mappings, listeners, nil
}

// forward accepts the connections of one port and pipes each to the guest's
// port, through the control channel.
func (h *host) forward(listener net.Listener, guestPort int) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = conn.Close() }()
			// Before the guest has booted nothing listens there, and such a connection must
			// neither count nor, when it closes, stop an instance that is still starting.
			if !h.booted() {
				return
			}
			// A forwarded port in use is a connection to the instance.
			id, ok := h.presence.add(kindPort)
			if !ok {
				return
			}
			defer h.presence.remove(id)
			guest, err := h.sandbox.Dial(protocol.PortControl)
			if err != nil {
				return
			}
			defer func() { _ = guest.Close() }()
			if err := protocol.WriteCommand(guest, fmt.Sprintf("%s %d", protocol.CommandForward, guestPort)); err != nil {
				return
			}
			reader := bufio.NewReader(guest)
			_ = guest.SetReadDeadline(time.Now().Add(protocol.AnswerTimeout))
			answer, err := protocol.ReadAnswer(reader)
			if err != nil || answer != "OK\n" {
				return
			}
			_ = guest.SetReadDeadline(time.Time{})
			done := make(chan struct{}, 2)
			go func() { _, _ = io.Copy(guest, conn); closeWrite(guest); done <- struct{}{} }()
			go func() { _, _ = io.Copy(conn, reader); closeWrite(conn); done <- struct{}{} }()
			<-done
			<-done
		}()
	}
}

// closeWrite ends the sending half of a connection that supports it.
func closeWrite(c net.Conn) {
	if half, ok := c.(interface{ CloseWrite() error }); ok {
		_ = half.CloseWrite()
	}
}
