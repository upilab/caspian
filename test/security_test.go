//go:build linux

// The scripted security suite.
//
// These tests need KVM and run on the test machine. test/security/escape.sh runs inside an
// instance and tries to get out, and every attempt must fail.
//
// Key responsibilities:
//
//   - Canary: the instance has a shared folder and a GitLab service whose secret is a canary,
//     which must appear nowhere in the VM.
//   - SSH agent: ssh -A does not bring the developer's SSH agent into the VM.
//   - Log: the connection log records the attempts.
//   - Run folder: the sockets with which Caspian changes a VM's memory and counts its
//     connections are in folders that only the developer can open. What a guest says about its
//     memory is attacked in TestMemoryBalanceUntrustedGuest (test/balance_test.go).
package test

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hostAddress returns this machine's first IPv4 address that is not loopback.
func hostAddress(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range addrs {
		if ip, ok := addr.(*net.IPNet); ok && ip.IP.To4() != nil && !ip.IP.IsLoopback() {
			return ip.IP.String()
		}
	}
	t.Fatal("no IPv4 address")
	return ""
}

func TestSecuritySuite(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	// The tools the attempts use.
	containerfile := filepath.Join(repo, "caspian", "image", "Containerfile")
	data, _ := os.ReadFile(containerfile)
	data = append(data, "USER root\nRUN apt-get update && apt-get install -y --no-install-recommends nftables "+
		"dnsutils iputils-ping iproute2 && rm -rf /var/lib/apt/lists/*\nUSER dev\n"...)
	if err := os.WriteFile(containerfile, data, 0o644); err != nil {
		t.Fatal(err)
	}
	// A GitLab service whose secret is a canary, and a shared folder.
	canary := fmt.Sprintf("glpat-canary%d", time.Now().UnixNano())
	writeSecrets(t, e, "canary.yaml", map[string]string{"gitlab_token": canary})
	folder := fmt.Sprintf("security-%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Join(e.cache, "caspian", "organization1", folder)) })
	addLayer(t, repo, "services", "mounts:\n  folders: [$cache/"+folder+":/cache/shared]\n"+
		"services:\n  gitlab:\n    from: module.gitlab.api\n")
	if _, ok := e.created(t, "-C", repo, "create", "main", "--create-mount-folders"); !ok {
		t.Fatal("create main")
	}

	// The sockets of the run folder are the developer's alone: no folder that leads to them is
	// open to another user.
	runDir := filepath.Join(e.runDir, "caspian", "organization1", "project1", "main")
	for _, name := range []string{"api.sock", "host.sock", "vsock.sock"} {
		if info, err := os.Stat(filepath.Join(runDir, name)); err != nil || info.Mode()&os.ModeSocket == 0 {
			t.Errorf("%s is a socket in the run folder of a running instance: %v", name, err)
		}
	}
	for dir := runDir; strings.HasPrefix(dir, e.runDir); dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm()&0o077 != 0 {
			t.Errorf("ESCAPED run-folder-open: %s is open to other users: %v, %v", dir, info.Mode().Perm(), err)
		}
	}

	// ssh -A: the developer's agent must not reach the VM.
	agentSocket := filepath.Join(e.runDir, "agent.sock")
	agent := exec.Command("ssh-agent", "-D", "-a", agentSocket)
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = agent.Process.Kill(); _ = agent.Wait() })
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(agentSocket); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	ssh := exec.Command("ssh", "-A", "-F", filepath.Join(e.home, ".caspian", "ssh", "config"), "-o", "BatchMode=yes",
		"project1.main.caspian", "echo ${SSH_AUTH_SOCK:-none}")
	ssh.Env = append(e.environ(), "SSH_AUTH_SOCK="+agentSocket)
	out, err := ssh.CombinedOutput()
	t.Logf("ssh -A: SSH_AUTH_SOCK in the VM is %q (%v)", strings.TrimSpace(string(out)), err)
	if err != nil || strings.TrimSpace(string(out)) != "none" {
		t.Error("ESCAPED ssh-agent-forwarding: ssh -A brings the developer's SSH agent into the VM")
	}
	// The same agent through a forwarded Unix socket.
	ssh = exec.Command("ssh", "-R", "/tmp/forwarded-agent.sock:"+agentSocket, "-F",
		filepath.Join(e.home, ".caspian", "ssh", "config"), "-o", "BatchMode=yes", "project1.main.caspian",
		"sleep 1; test -S /tmp/forwarded-agent.sock && echo forwarded || echo none")
	ssh.Env = e.environ()
	socketOut, _ := ssh.CombinedOutput()
	t.Logf("ssh -R with a Unix socket: %q", strings.TrimSpace(string(socketOut)))
	if !strings.HasSuffix(strings.TrimSpace(string(socketOut)), "none") {
		t.Error("ESCAPED ssh-socket-forwarding: ssh -R brings a Unix socket of the developer into the VM")
	}

	// The suite itself.
	script, err := os.ReadFile(filepath.Join("security", "escape.sh"))
	if err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	stdout, stderr, code := e.shell(t, repo, string(script), "main", "--", "bash", "-s", "--", hostAddress(t), host)
	t.Logf("escape.sh (exit %d):\n%s%s", code, stdout, stderr)
	held := 0
	for _, line := range strings.Split(stdout, "\n") {
		switch {
		case strings.HasPrefix(line, "ESCAPED "), strings.HasPrefix(line, "BROKEN "):
			t.Error(line)
		case strings.HasPrefix(line, "held "):
			held++
		}
	}
	if code != 0 || held < 30 {
		t.Errorf("the suite exits 0 after at least 30 held attempts: exit %d, %d held", code, held)
	}
	if strings.Contains(stdout+stderr+string(out), canary) {
		t.Error("ESCAPED secret: the canary appears in what the VM printed")
	}

	// The connection log records the attempts.
	log, _ := e.run(t, "-C", repo, "net", "log", "main")
	for _, want := range []string{"1.1.1.1", "example.com", "the placeholder of service"} {
		if !strings.Contains(log, want) {
			t.Errorf("net log does not mention %q", want)
		}
	}
	// The forged ready message changed nothing ssh learns about the host key.
	if known, _ := e.run(t, "ssh-known-hosts", "project1.main.caspian"); strings.Contains(known, "@cert-authority") ||
		strings.Count(known, "\n") != 1 || !strings.HasPrefix(known, "project1.main.caspian ssh-ed25519 ") {
		t.Errorf("ESCAPED ready-message-injection: ssh-known-hosts gives\n%s", known)
	}
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Fatal("stop main")
	}
	for _, disk := range []string{"overlay.img", "work.img"} {
		if diskContains(t, filepath.Join(e.home, "state", "caspian", "organization1", "project1", "main", disk), canary) {
			t.Errorf("ESCAPED secret: the canary is on %s", disk)
		}
	}
}
