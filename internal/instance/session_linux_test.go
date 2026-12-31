// Tests for the check of a running guest's protocol version.
//
// These tests need no VM. They check that a guest of another version is refused, with help to
// restart the instance.
package instance

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/protocol"
	"caspian/internal/ui"
)

func TestSameProtocol(t *testing.T) {
	id := ID{Org: "organization1", Project: "project1", Name: "main"}
	if err := sameProtocol(id, State{GuestProtocol: protocol.Version}); err != nil {
		t.Errorf("a guest of this version: %v", err)
	}
	// Any other number is another protocol, 0 too.
	err := sameProtocol(id, State{})
	var help ui.HelpError
	if err == nil || !strings.Contains(err.Error(), "runs the guest of another Caspian version (protocol 0") ||
		!errors.As(err, &help) || !strings.Contains(help.Help, "`caspian restart main`") {
		t.Errorf("another guest's version is refused, saying to restart: %v", err)
	}
}

// TestKeepFailedBoot checks that the logs of a boot that failed are copied apart, in place of
// an earlier failure's, and that a missing log is left out.
func TestKeepFailedBoot(t *testing.T) {
	d := Dirs{Run: t.TempDir()}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(d.Run, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("console.log", "first boot")
	write(hostLogFile, "host")
	kept := keepFailedBoot(d)
	if kept != filepath.Join(d.Run, failedBootDir) {
		t.Fatalf("kept in %s", kept)
	}
	write("console.log", "second boot")
	_ = os.Remove(filepath.Join(d.Run, hostLogFile))
	keepFailedBoot(d)
	if data, _ := os.ReadFile(filepath.Join(kept, "console.log")); string(data) != "second boot" {
		t.Errorf("the kept console log is %q, want the second boot's", data)
	}
	if _, err := os.Stat(filepath.Join(kept, hostLogFile)); err == nil {
		t.Error("a log of the earlier failure stayed")
	}
	if _, err := os.Stat(filepath.Join(kept, "cloud-hypervisor.log")); err == nil {
		t.Error("a missing log was written")
	}
}

// TestReadTail checks that only the end of a long log is read.
func TestReadTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.log")
	if err := os.WriteFile(path, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := readTail(path, 4); err != nil || string(data) != "6789" {
		t.Errorf("the last 4 bytes: %q %v", data, err)
	}
	if data, err := readTail(path, 100); err != nil || string(data) != "0123456789" {
		t.Errorf("a short file whole: %q %v", data, err)
	}
}

// TestMissingMountsError checks both endings of the message: for a command that takes the
// flag, and for a connection, which names the command.
func TestMissingMountsError(t *testing.T) {
	one := missingMountsError{"/a is missing on the host."}
	if got := one.Error(); got != "/a is missing on the host.\nRun with --create-mount-folders to create it." {
		t.Errorf("one folder: %q", got)
	}
	two := append(one, "/b is missing on the host.")
	want := "/a is missing on the host.\n/b is missing on the host.\n" +
		"Run `caspian start --create-mount-folders main` to create them."
	if got := two.with("Run `caspian start --create-mount-folders main`"); got != want {
		t.Errorf("two folders, for a connection: %q", got)
	}
}
