package instance

import (
	"errors"
	"net"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"caspian/internal/vm"
)

// newPresence returns a presence that counts its stops and records its last change.
func newPresence(background bool) (p *presence, stops *atomic.Int32, last *[]string) {
	stops, last = new(atomic.Int32), new([]string)
	p = &presence{background: background, stop: func() { stops.Add(1) },
		changed: func(_ bool, kinds []string) { *last = kinds }}
	return p, stops, last
}

func TestPresenceStopsWithTheLastConnection(t *testing.T) {
	p, stops, last := newPresence(false)
	shell, ok := p.add(KindShell)
	ssh, ok2 := p.add(KindSSH)
	if !ok || !ok2 || !reflect.DeepEqual(*last, []string{"shell", "ssh"}) {
		t.Fatalf("two connections: ok %v %v, kinds %v", ok, ok2, *last)
	}
	p.remove(shell)
	if stops.Load() != 0 {
		t.Error("the instance stopped while a connection was open")
	}
	p.remove(ssh)
	if stops.Load() != 1 {
		t.Errorf("the last connection closed: got %d stops, want 1", stops.Load())
	}
	if _, ok := p.add(KindShell); ok {
		t.Error("an instance that stops took a connection")
	}
	if p.toBackground() {
		t.Error("an instance that stops went to the background")
	}
}

func TestPresenceInTheBackground(t *testing.T) {
	p, stops, _ := newPresence(true)
	id, _ := p.add(KindShell)
	p.remove(id)
	p.expire()
	if stops.Load() != 0 {
		t.Fatal("an instance in the background stopped without its connections")
	}
	// Out of the background with a connection open: it stops when that one closes.
	id, _ = p.add(KindSSH)
	if kinds := p.release(); !reflect.DeepEqual(kinds, []string{"ssh"}) || stops.Load() != 0 {
		t.Fatalf("release with a connection: kinds %v, %d stops", kinds, stops.Load())
	}
	p.remove(id)
	if stops.Load() != 1 {
		t.Errorf("the last connection closed after the release: got %d stops, want 1", stops.Load())
	}
}

func TestPresenceReleaseAndBackAgain(t *testing.T) {
	p, stops, _ := newPresence(true)
	id, _ := p.add(KindShell)
	p.release()
	if !p.toBackground() || !p.inBackground() {
		t.Fatal("a running instance did not go back to the background")
	}
	p.remove(id)
	if stops.Load() != 0 {
		t.Error("an instance put back in the background stopped with its last connection")
	}
	if kinds := p.release(); len(kinds) != 0 || stops.Load() != 1 {
		t.Errorf("release without connections: kinds %v, %d stops, want none and 1", kinds, stops.Load())
	}
}

func TestPresenceExpire(t *testing.T) {
	// A connection started the instance and never came.
	p, stops, _ := newPresence(false)
	p.expire()
	if stops.Load() != 1 {
		t.Errorf("no connection came: got %d stops, want 1", stops.Load())
	}
	// It came, and is still open or closed again: the wait changes nothing.
	p, stops, _ = newPresence(false)
	p.add(KindShell)
	p.expire()
	if stops.Load() != 0 {
		t.Error("the wait stopped an instance with a connection")
	}
}

// noGuest is a sandbox whose guest does not answer.
type noGuest struct{ vm.Sandbox }

// Dial fails: the guest does not answer.
func (noGuest) Dial(uint32) (net.Conn, error) { return nil, errors.New("no guest") }

func TestPresenceSocket(t *testing.T) {
	d := Dirs{Run: t.TempDir()}
	p, stops, _ := newPresence(false)
	h := &host{dirs: d, presence: p, sandbox: noGuest{}}
	listener, err := listenPresence(d)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	go serveEach(listener, h.servePresence)

	shell, err := join(d, KindShell)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := join(d, "telnet"); err == nil {
		t.Error("a connection of an unknown kind was taken")
	}
	if err := toBackground(d); err != nil || !p.inBackground() {
		t.Errorf("to the background: %v, in it: %v", err, p.inBackground())
	}
	kinds, err := release(d)
	if err != nil || !reflect.DeepEqual(kinds, []string{"shell"}) {
		t.Errorf("release: kinds %v, %v; want the shell", kinds, err)
	}
	// The connection closes, as when its process ends: the instance stops.
	_ = shell.Close()
	for deadline := time.Now().Add(5 * time.Second); stops.Load() == 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if stops.Load() != 1 {
		t.Fatalf("the shell closed: got %d stops, want 1", stops.Load())
	}
	if _, err := join(d, KindSSH); !errors.Is(err, errStopping) {
		t.Errorf("a connection to an instance that stops: got %v, want errStopping", err)
	}
	if err := toBackground(d); !errors.Is(err, errStopping) {
		t.Errorf("to the background while it stops: got %v, want errStopping", err)
	}
	if kinds, err := release(d); err != nil || len(kinds) != 0 {
		t.Errorf("release while it stops: kinds %v, %v", kinds, err)
	}
}

// TestPresenceForwardedPortBeforeTheStarter checks that a forwarded port that is used and
// closed before the starter's connection came does not stop the instance, that the instance
// then stops with the starter's connection, and that without a starter it stops once the wait
// for it is over and the port is closed.
func TestPresenceForwardedPortBeforeTheStarter(t *testing.T) {
	p, stops, _ := newPresence(false)
	port, _ := p.add(kindPort)
	p.remove(port)
	if stops.Load() != 0 {
		t.Fatal("a forwarded port that closed before the starter came stopped the instance")
	}
	shell, ok := p.add(KindShell)
	if !ok {
		t.Fatal("the starter's connection is refused")
	}
	p.expire()
	p.remove(shell)
	if stops.Load() != 1 {
		t.Errorf("after the starter's connection closed: got %d stops, want 1", stops.Load())
	}

	// No starter comes: a port in use when the wait ends keeps the instance, until it closes.
	p, stops, _ = newPresence(false)
	port, _ = p.add(kindPort)
	p.expire()
	if stops.Load() != 0 {
		t.Error("the wait stopped an instance whose forwarded port is in use")
	}
	p.remove(port)
	if stops.Load() != 1 {
		t.Errorf("after the wait and the port's close: got %d stops, want 1", stops.Load())
	}
}
