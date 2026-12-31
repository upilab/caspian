// Tests for virtiofsd's command line and its start.
//
// These tests need no VM. They check the ID mapping of virtiofsd's command line, and that a
// virtiofsd that stops at start fails with its last log line, or its exit status when it logged
// nothing.
package cloudhypervisor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/vm"
)

func TestVirtiofsdArguments(t *testing.T) {
	args := virtiofsdArguments("/run/x.sock", vm.Share{Tag: "share0", Dir: "/cache", GuestUID: 1001, GuestGID: 1002},
		1000, 1000)
	want := "--socket-path=/run/x.sock --shared-dir=/cache " +
		"--translate-uid=map:1001:1000:1 --translate-uid=squash-guest:0:1000:1001 " +
		"--translate-uid=squash-guest:1002:1000:4294966293 " +
		"--translate-gid=map:1002:1000:1 --translate-gid=squash-guest:0:1000:1002 " +
		"--translate-gid=squash-guest:1003:1000:4294966292"
	if got := strings.Join(args, " "); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// TestVirtiofsdThatStopsSaysWhy checks that the error of a virtiofsd that
// stops at start carries its last log line, or its exit status when it logged
// nothing, since the next start of the share overwrites the log.
func TestVirtiofsdThatStopsSaysWhy(t *testing.T) {
	dir := t.TempDir()
	share := vm.Share{Tag: "share2", Dir: "/home/dev/docs"}
	cases := map[string]string{
		"echo '[2026-11-22T21:14:56Z WARN  virtiofsd::limits] Failure when trying to set the limit' >&2\n" +
			"echo \"[2026-11-22T21:14:56Z ERROR virtiofsd] Error creating pid file 'x': Resource busy\" >&2\n" +
			"exit 1": "virtiofsd for /home/dev/docs stopped: Error creating pid file 'x': Resource busy; see ",
		"exit 3": "virtiofsd for /home/dev/docs stopped: exit status 3; see ",
	}
	for script, want := range cases {
		fake := filepath.Join(dir, "virtiofsd")
		if err := os.WriteFile(fake, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := startOneVirtiofsd(context.Background(), fake, dir, share)
		if err == nil || !strings.HasPrefix(err.Error(), want) ||
			!strings.HasSuffix(err.Error(), filepath.Join(dir, "virtiofsd-share2.log")) {
			t.Errorf("got %v\nwant %s<log>", err, want)
		}
	}
}
