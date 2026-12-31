//go:build linux

// The background and the connections of a running instance.
//
// An instance runs while it is in the background or has a connection. Its host process knows both:
// every other caspian process tells it through a socket in the run folder, which only the developer
// can open. A connection is a connection to that socket, held open while it lasts, so a process
// that is killed closes it.
//
// Key responsibilities:
//
//   - Host process: [presence] counts the connections, keeps the background, and stops the
//     instance when the last connection closes outside the background; [host.servePresence]
//     answers the socket's requests.
//   - Other processes: [Connect] starts a stopped instance and holds a connection to it;
//     toBackground and release are what `caspian start` and `caspian stop` ask.

package instance

import (
	"bufio"
	"context"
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

	"caspian/internal/protocol"
	"caspian/internal/state"
	"caspian/internal/ui"
)

// Files of the background and the connections.
const (
	presenceSocket = "host.sock"  // in the run folder: the host process answers on it
	startLockFile  = "start.lock" // in the instance's folder: one start at a time
)

// backgroundEnv tells a new host process that its instance starts in the background.
const backgroundEnv = "CASPIAN_INSTANCE_BACKGROUND"

// kindPort is the kind of a forwarded port in use, which the host process counts itself.
const kindPort = "port"

// The requests on the socket, one line each, and their answers.
const (
	requestConnect    = "CONNECT"    // "CONNECT <kind>": "OK", then the connection is held open
	requestBackground = "BACKGROUND" // puts the instance in the background: "OK"
	requestRelease    = "RELEASE"    // takes it out: "STOPPING", or "WAITING <kinds>"
	answerOK          = "OK"
	answerStopping    = "STOPPING" // the instance stops: wait for it, then start it
	answerWaiting     = "WAITING"
)

// Waits of the background and the connections.
const (
	// firstConnectionWait is how long an instance that a connection started waits for it, once
	// it has booted. The connection comes at once; the wait only ends an instance whose starter
	// died. It is short, so that such an instance gives its memory back soon.
	firstConnectionWait = 5 * time.Second
	// closingWait is how long `caspian stop` waits for a connection that is just closing, such
	// as the one of an ssh command that ended a moment ago.
	closingWait = 250 * time.Millisecond
	// retryWait is the pause between two looks at an instance that starts or stops.
	retryWait = 50 * time.Millisecond
)

// errStopping says that the instance stops: its host process takes no connection anymore.
var errStopping = errors.New("the instance is stopping")

// presence is what a host process knows about its instance's background and connections.
type presence struct {
	mu         sync.Mutex
	background bool
	// stopping is true once the instance stops for good: no connection is taken after it.
	stopping bool
	// connected is true once the starter's connection came: a shell, an SSH session or a
	// mount. A forwarded port does not count for it: a program on the host that tries the port
	// again and again would otherwise, between the boot and the starter's connection, be the
	// first and the last connection, and stop the instance under the starter.
	connected bool
	// expired is true once the wait for the starter's connection is over (see expire).
	expired bool
	next    int
	open    map[int]string // the open connections' kinds
	// stop begins the stop of the instance; it may be called more than once.
	stop func()
	// changed records the background and the connections' kinds after each change.
	changed func(background bool, kinds []string)
}

// kinds returns the open connections' kinds, sorted. The caller holds mu.
func (p *presence) kinds() []string {
	kinds := make([]string, 0, len(p.open))
	for _, kind := range p.open {
		kinds = append(kinds, kind)
	}
	slices.Sort(kinds)
	return kinds
}

// stopIfUnused stops the instance when nothing keeps it running. The caller holds mu.
func (p *presence) stopIfUnused() {
	if !p.background && len(p.open) == 0 && !p.stopping {
		p.stopping = true
		p.stop()
	}
}

// add counts a new connection and returns its number, or false when the instance stops.
func (p *presence) add(kind string) (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopping {
		return 0, false
	}
	if p.open == nil {
		p.open = map[int]string{}
	}
	p.next++
	p.open[p.next] = kind
	if kind != kindPort {
		p.connected = true
	}
	p.changed(p.background, p.kinds())
	return p.next, true
}

// remove forgets a connection that closed. The last one outside the background stops the
// instance, with no wait.
func (p *presence) remove(id int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.open, id)
	p.changed(p.background, p.kinds())
	// Before the starter's connection has come, and while the wait for it lasts, a forwarded
	// port that closes stops nothing.
	if p.connected || p.expired {
		p.stopIfUnused()
	}
}

// toBackground puts the instance in the background, and returns false when it stops already.
func (p *presence) toBackground() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopping {
		return false
	}
	p.background = true
	p.changed(p.background, p.kinds())
	return true
}

// release takes the instance out of the background and returns the connections that keep it
// running. With none, the instance stops.
func (p *presence) release() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.background = false
	kinds := p.kinds()
	p.changed(p.background, kinds)
	p.stopIfUnused()
	return kinds
}

// inBackground reports whether the instance is in the background.
func (p *presence) inBackground() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.background
}

// shut makes the instance take no connection anymore, once it stops for any reason.
func (p *presence) shut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopping = true
}

// expire stops an instance that a connection started, when that connection never came.
func (p *presence) expire() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expired = true
	if !p.connected {
		p.stopIfUnused()
	}
}

// validKind reports whether another process may name a connection so.
func validKind(kind string) bool {
	return kind == KindShell || kind == KindSSH || kind == KindMount
}

// servePresence answers one request on the host process's socket. The other side is a caspian
// process of the same developer, since only they can open the run folder.
func (h *host) servePresence(conn net.Conn) {
	_ = conn.SetReadDeadline(time.Now().Add(protocol.AnswerTimeout))
	request, err := protocol.ReadAnswer(bufio.NewReader(conn))
	if err != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	verb, rest, _ := strings.Cut(strings.TrimSpace(request), " ")
	switch verb {
	case requestConnect:
		if !validKind(rest) {
			_, _ = fmt.Fprintln(conn, "ERROR unknown kind of connection")
			return
		}
		id, ok := h.presence.add(rest)
		if !ok {
			_, _ = fmt.Fprintln(conn, answerStopping)
			return
		}
		defer h.presence.remove(id)
		_, _ = fmt.Fprintln(conn, answerOK)
		// The connection lasts until the other side closes it, or ends.
		_, _ = io.Copy(io.Discard, conn)
	case requestBackground:
		if !h.presence.toBackground() {
			_, _ = fmt.Fprintln(conn, answerStopping)
			return
		}
		_, _ = fmt.Fprintln(conn, answerOK)
	case requestRelease:
		kinds := h.presence.release()
		if len(kinds) == 0 {
			_, _ = fmt.Fprintln(conn, answerStopping)
			return
		}
		_, _ = fmt.Fprintln(conn, answerWaiting+" "+strings.Join(kinds, ","))
	default:
		_, _ = fmt.Fprintln(conn, "ERROR unknown request")
	}
}

// listenPresence opens the host process's socket in the run folder.
func listenPresence(d Dirs) (net.Listener, error) {
	path := filepath.Join(d.Run, presenceSocket)
	_ = os.Remove(path)
	return net.Listen("unix", path)
}

// ask sends one request to an instance's host process and returns the connection with the
// answer's line.
func ask(d Dirs, request string) (net.Conn, string, error) {
	conn, err := net.DialTimeout("unix", filepath.Join(d.Run, presenceSocket), protocol.AnswerTimeout)
	if err != nil {
		return nil, "", err
	}
	_ = conn.SetDeadline(time.Now().Add(protocol.AnswerTimeout))
	if _, err := fmt.Fprintln(conn, request); err != nil {
		_ = conn.Close()
		return nil, "", err
	}
	answer, err := protocol.ReadAnswer(bufio.NewReader(conn))
	if err != nil {
		_ = conn.Close()
		return nil, "", err
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, strings.TrimSpace(answer), nil
}

// join opens a connection of a kind to a running instance. The instance counts it until the
// returned connection is closed, or this process ends.
func join(d Dirs, kind string) (io.Closer, error) {
	conn, answer, err := ask(d, requestConnect+" "+kind)
	if err != nil {
		return nil, err
	}
	switch answer {
	case answerOK:
		return conn, nil
	case answerStopping:
		_ = conn.Close()
		return nil, errStopping
	}
	_ = conn.Close()
	return nil, fmt.Errorf("the host process answered %q", answer)
}

// toBackground puts a running instance in the background.
func toBackground(d Dirs) error {
	conn, answer, err := ask(d, requestBackground)
	if err != nil {
		return err
	}
	_ = conn.Close()
	switch answer {
	case answerOK:
		return nil
	case answerStopping:
		return errStopping
	}
	return fmt.Errorf("the host process answered %q", answer)
}

// release takes a running instance out of the background, and returns the kinds of the
// connections that keep it running; with none, the instance stops.
func release(d Dirs) ([]string, error) {
	conn, answer, err := ask(d, requestRelease)
	if err != nil {
		return nil, err
	}
	_ = conn.Close()
	verb, rest, _ := strings.Cut(answer, " ")
	switch verb {
	case answerStopping:
		return nil, nil
	case answerWaiting:
		return strings.Split(rest, ","), nil
	}
	return nil, fmt.Errorf("the host process answered %q", answer)
}

// lockStart takes the lock of an instance's starts, so two commands or connections that start it
// at the same time do it one after the other. It waits until ctx ends (Ctrl-C).
func lockStart(ctx context.Context, d Dirs) (func(), error) {
	f, err := os.OpenFile(filepath.Join(d.State, startLockFile), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(retryWait):
		}
	}
}

// Connect opens a connection of a kind to an instance, and starts the instance first when it is
// stopped: an instance that a connection starts is not in the background, so it stops when its
// last connection closes. The instance counts the connection until the caller closes it, or this
// process ends. A connection never creates an instance.
func (m Manager) Connect(ctx context.Context, id ID, kind string) (io.Closer, error) {
	return Connect(ctx, m.Config.Paths, id, kind, func() (Manager, error) { return m, nil })
}

// Connect is [Manager.Connect] for a command that has no manager yet, such as `caspian
// ssh-proxy`: load gives the instance's manager, and is called only when the instance must start.
func Connect(ctx context.Context, paths state.Paths, id ID, kind string, load func() (Manager, error)) (io.Closer,
	error) {
	d := DirsOf(paths, id)
	if found, err := exists(d); err != nil || !found {
		return nil, errors.Join(err, ui.WithHelp(fmt.Errorf("there is no instance %s", id),
			fmt.Sprintf("create it with `caspian create %s`", id)))
	}
	// A running instance needs no lock and no configuration.
	if s, running := Running(d); running && s.Ready {
		if conn, err := join(d, kind); err == nil {
			return conn, nil
		}
	}
	unlock, err := lockStart(ctx, d)
	if err != nil {
		return nil, err
	}
	defer unlock()
	// An instance that stops takes no connection: wait for the stop to end, then start it.
	deadline := time.Now().Add(stopTimeout + bootTimeout)
	for time.Now().Before(deadline) {
		if _, running := Running(d); !running {
			// It may have been removed while this connection waited for the lock.
			if found, err := exists(d); err != nil || !found {
				return nil, errors.Join(err, fmt.Errorf("there is no instance %s", id))
			}
			m, err := load()
			if err != nil {
				return nil, err
			}
			if err := m.start(ctx, id, false); err != nil {
				// A connection takes no flag: name the command that does.
				var missing missingMountsError
				if errors.As(err, &missing) {
					return nil, errors.New(missing.with(fmt.Sprintf("Run `caspian start --create-mount-folders %s`", id)))
				}
				return nil, err
			}
			continue
		}
		if conn, err := join(d, kind); err == nil {
			// Another connection started it a moment ago: its boot may still run.
			if err := waitUntilReady(ctx, d); err != nil {
				_ = conn.Close()
				return nil, err
			}
			return conn, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(retryWait):
		}
	}
	return nil, ui.WithHelp(fmt.Errorf("the host process of %s takes no connection", id),
		fmt.Sprintf("stop it and start it again with `caspian restart --now %s`", id))
}

// connectionsText writes connections for a message: "2 connections", "1 connection".
func connectionsText(n int) string {
	if n == 1 {
		return "1 connection"
	}
	return fmt.Sprintf("%d connections", n)
}
