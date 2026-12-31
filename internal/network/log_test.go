// Tests for the connection log.
//
// These tests need no VM. They check that the log stops at its size limit and says so once.
package network

import (
	"bytes"
	"strings"
	"testing"
)

func TestLogSizeLimit(t *testing.T) {
	var out bytes.Buffer
	l := NewLogger(&out)
	l.MaxBytes = 400
	for range 50 {
		l.Log(Event{Kind: "dns", Decision: "blocked", Name: "name.example"})
	}
	if out.Len() > 600 || strings.Count(out.String(), "reached its size limit") != 1 {
		t.Errorf("log of %d bytes:\n%s", out.Len(), out.String())
	}
}
