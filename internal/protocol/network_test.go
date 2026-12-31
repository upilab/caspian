// Tests for the messages between host and guest.
//
// These tests need no VM. They check the TCP header and DNS messages both ways, that a broken
// header or an address with a zone is refused, shell frames and a command longer than a reader's
// default buffer.
package protocol

import (
	"bufio"
	"bytes"
	"net/netip"
	"strings"
	"testing"
)

func TestTCPHeaderRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	dst := netip.MustParseAddrPort("151.101.0.223:443")
	if err := WriteTCPHeader(&buf, dst); err != nil {
		t.Fatal(err)
	}
	buf.WriteString("client hello")
	r := bufio.NewReader(&buf)
	got, err := ReadTCPHeader(r)
	if err != nil {
		t.Fatal(err)
	}
	if got != dst {
		t.Fatalf("got %v, want %v", got, dst)
	}
	rest, _ := r.ReadString(0)
	if rest != "client hello" {
		t.Fatalf("data after the header %q", rest)
	}
}

func TestReadTCPHeaderRejectsGarbage(t *testing.T) {
	for _, input := range []string{"HELLO 1.2.3.4:5\n", "TCP nonsense\n", strings.Repeat("x", 300)} {
		if _, err := ReadTCPHeader(bufio.NewReader(strings.NewReader(input))); err == nil {
			t.Errorf("%q: want an error", input)
		}
	}
}

func TestReadTCPHeaderRejectsZones(t *testing.T) {
	if _, err := ReadTCPHeader(bufio.NewReader(strings.NewReader("TCP [2001:db8::5%1]:22\n"))); err == nil {
		t.Error("an address with a zone")
	}
	if _, err := ReadTCPHeader(bufio.NewReader(strings.NewReader("TCP [2001:db8::5]:22\n"))); err != nil {
		t.Errorf("an IPv6 address without a zone: %v", err)
	}
}

func TestDNSMessageRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	for _, msg := range [][]byte{[]byte("query one"), []byte("two")} {
		if err := WriteDNSMessage(&buf, msg); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"query one", "two"} {
		got, err := ReadDNSMessage(&buf)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

func TestFrames(t *testing.T) {
	var buf bytes.Buffer
	for _, f := range []struct {
		kind    byte
		payload []byte
	}{{FrameData, []byte("ls\n")}, {FrameResize, ResizePayload(120, 40)}, {FrameExit, ExitPayload(-3)}} {
		if err := WriteFrame(&buf, f.kind, f.payload); err != nil {
			t.Fatal(err)
		}
	}
	kind, payload, err := ReadFrame(&buf)
	if err != nil || kind != FrameData || string(payload) != "ls\n" {
		t.Fatalf("data: %c %q %v", kind, payload, err)
	}
	_, payload, _ = ReadFrame(&buf)
	if c, r, ok := ParseResize(payload); !ok || c != 120 || r != 40 {
		t.Errorf("resize: %d %d", c, r)
	}
	_, payload, _ = ReadFrame(&buf)
	if code := ParseExit(payload); code != -3 {
		t.Errorf("exit code %d", code)
	}
}

func TestLongCommand(t *testing.T) {
	long := "EXEC 0 80 24 xterm " + strings.Repeat("A", 100000)
	got, err := ReadCommand(NewCommandReader(strings.NewReader(long + "\n")))
	if err != nil || got != long {
		t.Fatalf("a long command line is read whole: %d bytes, %v", len(got), err)
	}
	if _, err := ReadCommand(NewCommandReader(strings.NewReader(strings.Repeat("A", 300<<10) + "\n"))); err == nil {
		t.Error("a command line beyond the limit is refused")
	}
}
