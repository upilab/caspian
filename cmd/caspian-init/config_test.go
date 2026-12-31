//go:build linux

// Tests for the configuration the guest writes.
//
// These tests need no VM. They check that /etc/environment keeps the image's lines and replaces
// Caspian's block, and the configuration file in /etc/caspian.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"caspian/internal/protocol"
)

func TestWriteEnvironmentKeepsImageLinesAndReplacesItsBlock(t *testing.T) {
	path := writeFile(t, "environment", "PATH=\"/usr/bin\"\n")
	config := protocol.GuestConfig{AuthorityPEM: "pem",
		Env: map[string]string{"GITLAB_TOKEN": "caspian-placeholder-gitlab"}}
	for range 2 { // a second boot must not duplicate the block
		if err := writeEnvironment(path, config); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{`PATH="/usr/bin"`, `GITLAB_TOKEN="caspian-placeholder-gitlab"`,
		`NODE_EXTRA_CA_CERTS="/etc/ssl/certs/ca-certificates.crt"`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %s in:\n%s", want, text)
		}
	}
	if strings.Count(text, envBegin) != 1 {
		t.Errorf("the block appears %d times:\n%s", strings.Count(text, envBegin), text)
	}
}

func TestWriteConfigFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "caspian")
	if err := os.Mkdir(dir, 0o700); err != nil { // as when the SSH host key's folder made it
		t.Fatal(err)
	}
	if err := writeConfigFile(dir, "# header\nservices:\n"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.yaml"))
	info, _ := os.Stat(filepath.Join(dir, "config.yaml"))
	folder, _ := os.Stat(dir)
	if err != nil || string(data) != "# header\nservices:\n" || info.Mode().Perm() != 0o644 ||
		folder.Mode().Perm() != 0o755 {
		t.Errorf("config.yaml readable by all, in a folder all may enter: %q %v %v", data, info, folder)
	}
	if err := writeConfigFile(filepath.Join(t.TempDir(), "none"), ""); err != nil {
		t.Errorf("no configuration, nothing to write: %v", err)
	}
}
