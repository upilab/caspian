//go:build linux

// System test of an instance's network, services and port forwards on the example project.
//
// These tests need KVM and the test tokens, and run on the test machine.
//
// Key responsibilities:
//
//   - Ports: network.ports "auto" and pinned, and a taken port refused.
//   - Network log: a blocked destination in `caspian net log` and its --suggest line.
//   - Services: the GitLab service with the bot's real token, read from the host-side secrets file
//     named by $CASPIAN_TEST_SECRETS, which never enters the VM, and a secret replaced in a
//     running instance.
//   - Secrets: no real token on the VM's disks.
package test

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// testToken reads one NAME=value line of the test secrets file.
func testToken(t *testing.T, name string) string {
	t.Helper()
	path := os.Getenv("CASPIAN_TEST_SECRETS")
	if path == "" {
		t.Skip("set CASPIAN_TEST_SECRETS to the host-side file with the test tokens")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if value, ok := strings.CutPrefix(scanner.Text(), name+"="); ok {
			return value
		}
	}
	t.Fatalf("%s has no %s", path, name)
	return ""
}

// writeSecret writes the org's secret file for the GitLab service.
func writeSecret(t *testing.T, e env, value string) {
	t.Helper()
	writeSecrets(t, e, "gitlab.yaml", map[string]string{"gitlab_token": value})
}

// freePort returns a TCP port nothing listens on.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

func TestNetworkServicesAndPorts(t *testing.T) {
	token := testToken(t, "GITLAB_TOKEN")
	e := setup(t)
	repo := copyProject(t, e)
	writeSecret(t, e, token)
	pinned := freePort(t)
	// A name for a server on this machine's LAN address: its port is allowed
	// by a tcp:// rule that uses the name, another port is not.
	lan := lanAddress(t)
	allowedPeer, blockedPeer := peerServer(t), peerServer(t)
	addLayer(t, repo, "network", fmt.Sprintf(`user:
  name: Jane Doe
  email: jane@organization1.example

services:
  lan:
    network:
      hosts:
        lan_peer: %s
        lan-peer.local: %s
      allow: ["tcp://lan_peer:%d"]
      ports:
        8000: auto

  gitlab:
    http:
      hosts: [gitlab.com]
      token: $secret.gitlab_token
      headers: [Authorization, PRIVATE-TOKEN]
      allow: ["GET /api/v4/user"]
    git:
      placeholder: $secret.gitlab_token.placeholder
      user:
        email: jane@gitlab.example
    network:
      allow: [gitlab.com]
    env:
      GITLAB_TOKEN: $secret.gitlab_token.placeholder

# A fixed host port belongs to one instance.
instances:
  main:
    services:
      lan:
        network:
          ports:
            8001: %d
`, lan, lan, allowedPeer, pinned))

	out, ok := e.created(t, "-C", repo, "create", "main")
	if !ok {
		t.Fatal("create main")
	}
	auto := regexp.MustCompile(`Forwarded  port 8000  to 127\.0\.0\.1:(\d+)`).FindStringSubmatch(out)
	if auto == nil || !strings.Contains(out, fmt.Sprintf("Forwarded  port 8001  to 127.0.0.1:%d", pinned)) {
		t.Fatalf("start prints both ports:\n%s", out)
	}

	// Port forwards: a web server in the VM, reached from the host.
	serve := "(nohup python3 -m http.server %d >/dev/null 2>&1 &)"
	e.inVM(t, "main", "cd /tmp && echo forwarded > index.html && "+fmt.Sprintf(serve, 8000)+" && "+
		fmt.Sprintf(serve, 8001)+" && sleep 1")
	for _, port := range []string{auto[1], fmt.Sprint(pinned)} {
		response, err := http.Get("http://127.0.0.1:" + port + "/index.html")
		if err != nil {
			t.Errorf("port %s: %v", port, err)
			continue
		}
		body, _ := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if strings.TrimSpace(string(body)) != "forwarded" {
			t.Errorf("port %s answered %q", port, body)
		}
	}
	// Names for machines are in /etc/hosts; a rule that uses the name lets its
	// port through and nothing else on that address.
	if got := e.inVM(t, "main", "getent ahostsv4 lan-peer.local"); !strings.HasPrefix(got, lan) {
		t.Errorf("lan-peer.local resolves to %q, want %s", got, lan)
	}
	// The standard links of /dev exist, so process substitution works.
	if got := e.inVM(t, "main", `bash -c 'cat <(echo substituted)'`); got != "substituted" {
		t.Errorf("process substitution in the VM: %q", got)
	}
	dial := `timeout 10 bash -c 'read -t 5 line < /dev/tcp/%s/%d && echo "$line"' 2>&1 || echo refused`
	if got := e.inVM(t, "main", fmt.Sprintf(dial, "lan_peer", allowedPeer)); got != "peer" {
		t.Errorf("the allowed port of a name for a machine answers %q", got)
	}
	if got := e.inVM(t, "main", fmt.Sprintf(dial, "lan-peer.local", allowedPeer)); got != "peer" {
		t.Errorf("a second name for the address is the same address: %q", got)
	}
	if got := e.inVM(t, "main", fmt.Sprintf(dial, "lan_peer", blockedPeer)); !strings.Contains(got, "refused") {
		t.Errorf("another port of the address is not allowed: %q", got)
	}
	declareInstance(t, repo, "instance1", fmt.Sprintf("services:\n  lan:\n    network:\n      ports:\n        8001: %d\n",
		pinned))
	out, ok = e.created(t, "-C", repo, "create", "instance1")
	if ok || !strings.Contains(out, "address already in use") {
		t.Error("a pinned port that is taken stops create with the reason")
	}

	// The service: the VM sees the placeholder, the request gets the token.
	// The secret's file names none, so it is the one secret set proposes:
	// the token's prefix, then caspian-placeholder-<name>.
	const placeholder = "glpat-caspian-placeholder-gitlab_token"
	if got := e.inVM(t, "main", `bash -lc 'echo $GITLAB_TOKEN'`); got != placeholder {
		t.Errorf("the VM sees %q, not the placeholder", got)
	}
	// Git gets it from /etc/caspian/git-credentials, only for the service's host.
	fill := `printf 'protocol=https\nhost=%s\n\n' | GIT_TERMINAL_PROMPT=0 git credential fill 2>&1`
	if got := e.inVM(t, "main", fmt.Sprintf(fill, "gitlab.com")); !strings.Contains(got,
		"password="+placeholder) {
		t.Errorf("Git gets the placeholder for gitlab.com: %q", got)
	}
	// A URL that writes HTTPS's default port names the same service.
	if got := e.inVM(t, "main", fmt.Sprintf(fill, "gitlab.com:443")); !strings.Contains(got,
		"password="+placeholder) {
		t.Errorf("Git gets the placeholder for gitlab.com:443: %q", got)
	}
	if got := e.inVM(t, "main", fmt.Sprintf(fill, "example.org")+" || true"); strings.Contains(got, "placeholder") {
		t.Errorf("Git gets no placeholder for another host: %q", got)
	}
	// Git commits with the configuration's user, with nothing set in the VM,
	// and with the entry's git.user in a repository of the service's host.
	author := `cd "$(mktemp -d)" && git init -q . && git var GIT_AUTHOR_IDENT`
	if got := e.inVM(t, "main", author); !strings.HasPrefix(got, "Jane Doe <jane@organization1.example> ") {
		t.Errorf("Git's author is the configuration's user: %q", got)
	}
	author = `cd "$(mktemp -d)" && git init -q . && git remote add origin https://gitlab.com/group/project.git && ` +
		`git var GIT_AUTHOR_IDENT`
	if got := e.inVM(t, "main", author); !strings.HasPrefix(got, "Jane Doe <jane@gitlab.example> ") {
		t.Errorf("in a repository on gitlab.com, the author's email is the entry's: %q", got)
	}
	// A URL that writes HTTPS's default port names the same service.
	author = `cd "$(mktemp -d)" && git init -q . && git remote add origin https://gitlab.com:443/group/project.git && ` +
		`git var GIT_AUTHOR_IDENT`
	if got := e.inVM(t, "main", author); !strings.HasPrefix(got, "Jane Doe <jane@gitlab.example> ") {
		t.Errorf("with the default port in the URL, the author's email is the entry's: %q", got)
	}
	api := `curl -s -H "PRIVATE-TOKEN: $GITLAB_TOKEN" https://gitlab.com/api/v4/user`
	if got := e.inVM(t, "main", "bash -lc '"+api+"'"); !strings.Contains(got, `"username"`) {
		t.Errorf("the GitLab API answers through the service: %.200s", got)
	}
	// A replaced secret takes effect without a restart.
	writeSecret(t, e, "glpat-caspian-test-wrong-token")
	if got := e.inVM(t, "main", "bash -lc '"+api+"'"); !strings.Contains(got, "was rejected") {
		t.Errorf("a wrong token gives the clear message: %.200s", got)
	}
	writeSecret(t, e, token)
	if got := e.inVM(t, "main", "bash -lc '"+api+"'"); !strings.Contains(got, `"username"`) {
		t.Errorf("the right token works again: %.200s", got)
	}

	// A blocked destination, in the log and in the suggestion.
	e.inVM(t, "main", "curl -s --max-time 5 https://example.org >/dev/null || true")
	if out, _ := e.run(t, "-C", repo, "net", "log", "main"); !regexp.MustCompile(`blocked\s+dns\s+example\.org`).
		MatchString(out) {
		t.Error("net log shows the blocked name")
	}
	// The suggestion holds the blocked port of the machine's address, which
	// was dialed above, and the blocked name, but never a name for a machine.
	want := fmt.Sprintf("services:\n  project1:\n    network:\n      allow: [\"tcp://%s:%d\", \"example.org\"]", lan,
		blockedPeer)
	if out, _ := e.run(t, "-C", repo, "net", "log", "main", "--suggest"); !strings.Contains(out, want) {
		t.Errorf("net log --suggest prints %s:\n%s", want, out)
	}

	// The Git service turned off: after a restart, Git in the VM has neither
	// its placeholder nor the configuration's author, which the VM's disk
	// held since the first start.
	addLayer(t, repo, "without-gitlab", "services:\n  gitlab: false\n")
	if out, ok := e.timed(t, "-C", repo, "restart", "main", "--now"); !ok {
		t.Fatalf("restart main without the Git service:\n%s", out)
	}
	if got := e.inVM(t, "main", gitUserName); got != "none" {
		t.Errorf("without the Git service, Git has no author from the configuration: user.name = %q", got)
	}
	if got := e.inVM(t, "main", fmt.Sprintf(fill, "gitlab.com")+" || true"); strings.Contains(got, "placeholder") {
		t.Errorf("without the Git service, Git has no placeholder for gitlab.com: %q", got)
	}

	// No real token anywhere on the VM's disks.
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Fatal("stop main")
	}
	for _, disk := range []string{"overlay.img", "work.img"} {
		if diskContains(t, filepath.Join(e.home, "state", "caspian", "organization1", "project1", "main", disk), token) {
			t.Errorf("the real token is on %s", disk)
		}
	}
}

// lanAddress returns an IPv4 address of this machine that is not loopback,
// which the VM reaches through the host.
func lanAddress(t *testing.T) string {
	t.Helper()
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP.To4() != nil && !ipNet.IP.IsLoopback() {
			return ipNet.IP.String()
		}
	}
	t.Skip("this machine has no IPv4 address besides loopback")
	return ""
}

// peerServer listens on every address of this machine, answers each
// connection with "peer" and returns its port.
func peerServer(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("peer\n"))
			_ = c.Close()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

// diskContains reports whether a sparse disk image contains text. It reads
// only the parts that hold data (SEEK_DATA, SEEK_HOLE), in pieces that
// overlap by the text's length, so a 40 GB disk needs neither 40 GB of
// memory nor of reading.
func diskContains(t *testing.T, path, text string) bool {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	needle := []byte(text)
	buf := make([]byte, 4<<20)
	offset := int64(0)
	for {
		start, err := f.Seek(offset, unix.SEEK_DATA)
		if err != nil {
			return false // no data after offset
		}
		end, err := f.Seek(start, unix.SEEK_HOLE)
		if err != nil {
			t.Fatal(err)
		}
		for pos := start; pos < end; {
			n, err := f.ReadAt(buf[:min(int64(len(buf)), end-pos)], pos)
			if bytes.Contains(buf[:n], needle) {
				return true
			}
			if err != nil || n <= len(needle) {
				break
			}
			pos += int64(n - len(needle))
		}
		offset = end
	}
}
