//go:build linux

// System test of `caspian image build`, `image ls` and `image rm` with the builder VM.
//
// These tests need KVM and run on the test machine, on the example project
// (test/fixtures/project1-caspian). The file also holds the setup the other system tests share.
//
// Key responsibilities:
//
//   - Setup: builds caspian-init, the initramfs with caspian-guest and a caspian binary with
//     a component manifest from the current code, and takes the kernel, the builder disk, Cloud
//     Hypervisor and the static mke2fs from $CASPIAN_COMPONENTS, as `scripts/build.py`
//     leaves them.
//   - Builds: a build, --force with the build cache, refusals, and Ctrl-C while the builder runs.
//   - Rebuilds: a forced build recreates the instances on its version; --no-cache runs every step.
//   - Images: a built image without what Caspian needs is refused, naming what is missing, and
//     the org's base is built in the builder like a release user's.
package test

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"caspian/internal/selfupdate"
	"caspian/internal/state"
	"caspian/test/kvmtest"
)

// env is the environment of the caspian commands: a scratch home with its
// own state, and no token, so nothing is downloaded. The image tests have
// their own cache too; the others share the build cache in
// $CASPIAN_TEST_CACHE, if set, so their images build from it.
type env struct {
	caspian string
	home    string
	cache   string
	// runDir is the run folder, kept short in /tmp: a Unix socket's path has
	// a limit of 108 bytes, which a folder under the test's own one exceeds.
	runDir string
}

// environ returns the environment of the caspian commands.
func (e env) environ() []string {
	return append(os.Environ(), "HOME="+e.home, "XDG_STATE_HOME="+filepath.Join(e.home, "state"),
		"XDG_CACHE_HOME="+e.cache, "XDG_RUNTIME_DIR="+e.runDir, "GITLAB_TOKEN=")
}

// run runs caspian with arguments and returns its combined output and
// whether it succeeded.
func (e env) run(t *testing.T, args ...string) (string, bool) {
	t.Helper()
	cmd := exec.Command(e.caspian, args...)
	cmd.Env = e.environ()
	out, err := cmd.CombinedOutput()
	t.Logf("caspian %s:\n%s", strings.Join(args, " "), lastLines(string(out), 12))
	return string(out), err == nil
}

// lastLines returns the last n lines of a text.
func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	return strings.Join(lines[max(len(lines)-n, 0):], "\n")
}

// mustRun runs a helper command in the repository and fails the test on error.
func mustRun(t *testing.T, extraEnv []string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), extraEnv...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %s: %v", name, strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out))
}

// setup builds the components that follow the code and a caspian binary
// whose manifest names them, installed in a scratch home.
func setup(t *testing.T) env {
	kvmtest.Require(t)
	prebuilt := os.Getenv("CASPIAN_COMPONENTS")
	if prebuilt == "" {
		t.Skip("set CASPIAN_COMPONENTS to a folder with vmlinux, builder.ext4, cloud-hypervisor and mke2fs")
	}
	home := t.TempDir()
	dir := filepath.Join(home, "components")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"vmlinux", "builder.ext4", "cloud-hypervisor"} {
		mustRun(t, nil, "cp", "--sparse=always", filepath.Join(prebuilt, file), dir)
	}
	const version = "0.0.0-system-test"
	initBinary := filepath.Join(dir, "caspian-init")
	mustRun(t, []string{"CGO_ENABLED=0"}, "go", "build", "-trimpath", "-ldflags", "-X main.version="+version,
		"-o", initBinary, "./cmd/caspian-init")
	// The release folder, /opt/caspian in the VMs and builds.
	release := filepath.Join(home, "release")
	mustRun(t, []string{"CGO_ENABLED=0"}, "go", "build", "-trimpath", "-ldflags", "-X main.version="+version,
		"-o", filepath.Join(release, "bin", "caspian-guest"), "./cmd/caspian-guest")
	mustRun(t, nil, "go", "run", "./components/initramfs/mkinitramfs", "-init", initBinary,
		"-mke2fs", filepath.Join(prebuilt, "mke2fs"), "-opt", release, "-o", filepath.Join(dir, "initramfs.cpio.gz"))
	manifest := installComponents(t, home, dir, version)
	caspian := filepath.Join(home, "caspian")
	mustRun(t, []string{"CGO_ENABLED=0"}, "go", "build", "-o", caspian, "-ldflags",
		"-X main.version="+version+" -X caspian/internal/selfupdate.manifestBase64="+manifest,
		"./cmd/caspian")
	// limits.memory must be set before any VM starts.
	writeHostFile(t, home, "8GB", "")
	run, err := os.MkdirTemp("/tmp", "caspian-run-")
	if err != nil {
		t.Fatal(err)
	}
	// A failed test keeps the run folder, which holds its instances' logs:
	// a VM that did not boot leaves nothing else to read.
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the instances' logs are kept in %s", run)
			return
		}
		_ = os.RemoveAll(run)
	})
	e := env{caspian: caspian, home: home, cache: filepath.Join(home, "cache"), runDir: run}
	if shared := os.Getenv("CASPIAN_TEST_CACHE"); shared != "" && !strings.HasPrefix(t.Name(), "TestImage") {
		e.cache = shared
	}
	t.Cleanup(e.stopAll)
	return e
}

// installComponents puts the components in dir into the store of the scratch home, as a download
// would, writes dir/manifest.json, which names them, and returns it in base64 for the binary's build.
func installComponents(t *testing.T, home, dir, version string) string {
	t.Helper()
	caspian := state.Home{User: home, Dir: filepath.Join(home, ".caspian")}
	m := selfupdate.Manifest{Version: version}
	for _, c := range []selfupdate.Component{
		{Name: "kernel", Version: "0.0.0-prebuilt", File: "vmlinux"},
		{Name: "initramfs", Version: version, File: "initramfs.cpio.gz"},
		{Name: "cloud-hypervisor", Version: "0.0.0-prebuilt", File: "cloud-hypervisor"},
		{Name: "builder", Version: "0.0.0-prebuilt", File: "builder.ext4"},
	} {
		built := filepath.Join(dir, c.File)
		c.SHA256, _, _ = strings.Cut(mustRun(t, nil, "sha256sum", built), " ")
		stored := selfupdate.Path(caspian, c)
		if err := os.MkdirAll(filepath.Dir(stored), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(built, stored); err != nil {
			t.Fatal(err)
		}
		m.Components = append(m.Components, c)
	}
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(manifest)
}

// stopAll stops every host process the test started, even after a failure,
// so no VM outlives its test: SIGTERM, which powers the guest off, then
// SIGKILL after 30 seconds.
func (e env) stopAll() {
	records, _ := filepath.Glob(filepath.Join(e.runDir, "caspian", "*", "*", "*", "state.json"))
	var pids []int
	for _, path := range records {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var state struct {
			PID int `json:"pid"`
		}
		if json.Unmarshal(data, &state) == nil && state.PID > 0 && syscall.Kill(state.PID, syscall.SIGTERM) == nil {
			pids = append(pids, state.PID)
		}
	}
	deadline := time.Now().Add(30 * time.Second)
	for _, pid := range pids {
		for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
		}
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// writeHostFile writes ~/.caspian/host.yaml with limits.memory, which must
// be set before any VM starts, and more lines after it.
func writeHostFile(t *testing.T, home, memory, more string) {
	t.Helper()
	path := filepath.Join(home, ".caspian", "host.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("limits:\n  memory: "+memory+"\n"+more), 0o644); err != nil {
		t.Fatal(err)
	}
}

// copyProject copies the example project's setup repository, so the test
// never writes into the repository, and adds its org as `caspian org add`
// does: its org.yaml names its secrets folder.
func copyProject(t *testing.T, e env) string {
	t.Helper()
	repo := filepath.Join(e.home, "project1-caspian")
	mustRun(t, nil, "cp", "-r", "test/fixtures/project1-caspian", repo)
	if _, err := os.Stat(filepath.Join(e.home, ".caspian", "orgs", "organization1")); err != nil {
		if out, ok := e.run(t, "org", "add", "organization1"); !ok {
			t.Fatalf("org add organization1: %s", out)
		}
	}
	return repo
}

// addLayer writes caspian.<name>.yaml beside the copy's caspian.yaml: a layer
// that Caspian merges after it, so a test adds what it needs without
// changing the example's text.
func addLayer(t *testing.T, repo, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, "caspian."+name+".yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeSecrets writes a secrets file with the values by name, as a developer
// would, into organization1's secrets folder, which its org.yaml names.
func writeSecrets(t *testing.T, e env, file string, values map[string]string) {
	t.Helper()
	dir := filepath.Join(e.home, ".caspian", "orgs", "organization1", "secrets")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)
	content := "secrets:\n"
	for _, name := range names {
		content += fmt.Sprintf("  %s:\n    value: %q\n", name, values[name])
	}
	if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// declareInstance declares an instance other than main in a copy of the
// example project, in caspian.<name>.yaml, with its section's content: YAML
// at the left margin, or "" for the project's configuration.
func declareInstance(t *testing.T, repo, name, content string) {
	t.Helper()
	section := "instances:\n  " + name + ": {}\n"
	if content != "" {
		section = "instances:\n  " + name + ":\n" + indent(content, "    ")
	}
	addLayer(t, repo, name, section)
}

// indent adds a prefix to every line of a text that is not empty.
func indent(text, prefix string) string {
	lines := strings.SplitAfter(text, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) != "" {
			lines[i] = prefix + line
		}
	}
	return strings.Join(lines, "")
}

func TestImageBuild(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)

	out, ok := e.run(t, "-C", repo, "image", "build")
	if !ok || !strings.Contains(out, "Built  organization1/project1:1") {
		t.Fatal("the example project's image must build")
	}
	if out, _ := e.run(t, "-C", repo, "image", "ls"); !regexp.MustCompile(
		`organization1/project1:1\s+[0-9a-f]{12}\s+[0-9a-f]{12}\s+\d+ MB`).MatchString(out) {
		t.Error("image ls lists the image with its hash, build ID and size")
	}
	if out, ok := e.run(t, "-C", repo, "image", "build"); ok || !strings.Contains(out, "--force") {
		t.Error("an existing version is refused without --force")
	}
	if out, ok := e.run(t, "-C", repo, "image", "build", "--force"); !ok || !strings.Contains(out, "Using cache") {
		t.Error("--force builds again, reusing the build cache")
	}

	// An instance that uses the image keeps it.
	instance := filepath.Join(e.home, "state", "caspian", "organization1", "project1", "main")
	if err := os.MkdirAll(instance, 0o755); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(instance, "instance.json")
	if err := os.WriteFile(record, []byte(`{"image": "organization1/project1:1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, ok := e.run(t, "-C", repo, "image", "rm", "project1:1"); ok ||
		!strings.Contains(out, "organization1.project1.main") {
		t.Error("image rm refuses an image in use, naming the instance")
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.run(t, "-C", repo, "image", "rm", "project1:1"); !ok {
		t.Error("image rm removes an unused image")
	}
}

// Ctrl-C stops a build while the builder VM runs: the VM stops, nothing is
// stored or left behind, and caspian exits with 130 at once.
func TestCtrlCStopsABuild(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	// A last step that runs until Ctrl-C; the steps before it may come from
	// the build cache.
	containerfile := filepath.Join(repo, "caspian", "image", "Containerfile")
	data, err := os.ReadFile(containerfile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(containerfile, append(data, "RUN sleep 600\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(e.caspian, "-C", repo, "image", "build")
	cmd.Env = e.environ()
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 1000)
	go func() {
		scanner := bufio.NewScanner(output)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	var out strings.Builder
	for line := range lines {
		out.WriteString(line + "\n")
		if strings.Contains(line, "RUN sleep 600") {
			break
		}
	}
	time.Sleep(time.Second)
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	interrupted := time.Now()
	for line := range lines {
		out.WriteString(line + "\n")
	}
	err = cmd.Wait()
	t.Logf("caspian image build, Ctrl-C in its last step:\n%s", lastLines(out.String(), 12))
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 130 || !strings.Contains(out.String(), "Interrupted.") {
		t.Errorf("exit with 130 and say so: %v", err)
	}
	if took := time.Since(interrupted); took > 15*time.Second {
		t.Errorf("stopping took %s", took)
	}
	if exec.Command("pgrep", "-f", e.runDir).Run() == nil {
		t.Error("the builder VM stopped")
	}
	images := filepath.Join(e.home, "state", "caspian", "organization1", "images", "project1")
	if left, _ := filepath.Glob(filepath.Join(images, "*")); len(left) > 0 {
		t.Errorf("an interrupted build stores nothing: %v", left)
	}
}

// A forced build replaces a version that an instance uses, and recreates
// the instance on it; --no-cache runs every step again.
func TestRebuildRecreatesItsInstances(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}
	e.inVM(t, "main", "echo kept > /work/marker && sudo touch /opt/outside")
	before, _ := e.run(t, "-C", repo, "image", "ls")
	out, ok := e.timed(t, "-C", repo, "image", "build", "--force", "--no-cache")
	if !ok || !strings.Contains(out, "Building organization1/project1:1 again") ||
		!strings.Contains(out, "organization1.project1.main   running") ||
		!strings.Contains(out, "Recreated  organization1.project1.main  on organization1/project1:1") ||
		strings.Contains(out, "Using cache") {
		t.Fatalf("image build --force --no-cache:\n%s", out)
	}
	after, _ := e.run(t, "-C", repo, "image", "ls")
	buildID := regexp.MustCompile(`organization1/project1:1\s+[0-9a-f]{12}\s+([0-9a-f]{12})`)
	b, a := buildID.FindStringSubmatch(before), buildID.FindStringSubmatch(after)
	if b == nil || a == nil || b[1] == a[1] {
		t.Errorf("a build without the cache has a new build ID:\n%s\n%s", before, after)
	}
	if out, _ := e.run(t, "status"); !regexp.MustCompile(`organization1.project1.main\s+running`).MatchString(out) {
		t.Errorf("the instance runs again:\n%s", out)
	}
	if got := e.inVM(t, "main", "cat /work/marker; test -e /opt/outside && echo outside-kept || true"); got != "kept" {
		t.Errorf("/work stays and the system layer is new: %q", got)
	}
}

func TestImageRequirements(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	// Plain Ubuntu lacks what Caspian needs.
	containerfile := []byte("FROM docker.io/library/ubuntu:26.04\n")
	if err := os.WriteFile(filepath.Join(repo, "caspian", "image", "Containerfile"), containerfile, 0o644); err != nil {
		t.Fatal(err)
	}
	out, ok := e.run(t, "-C", repo, "image", "build")
	if ok {
		t.Fatal("an image without sshd and the dev user must be refused")
	}
	for _, missing := range []string{"sshd", "update-ca-certificates", "a dev user"} {
		if !strings.Contains(out, missing) {
			t.Errorf("the refusal names %q", missing)
		}
	}
}

// The org's base: Caspian's default, built in the build cache by the first
// build that needs it and reused after; the org's own, which a change
// rebuilds; and a build without the cache, which builds it again.
func TestImageFromBase(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	// The default base holds only what Caspian needs, without systemd (ps comes with sshd), and
	// its builds find caspian-guest; module.developer.basic then adds the everyday tools.
	containerfile := "FROM caspian/1/ubuntu:26.04\nRUN caspian-guest --version\n" +
		"RUN for t in git vim curl wget less nano ip nc dig python3 systemctl; do " +
		"! command -v $t >/dev/null || { echo \"the base has $t\"; exit 1; }; done\n" +
		"ARG CASPIAN_TOOLS\nRUN caspian-guest tools install\n" +
		"RUN for t in git vim curl wget less nano ps ip nc dig; do " +
		"command -v $t >/dev/null || { echo \"missing $t\"; exit 1; }; done; " +
		"test -f /usr/share/bash-completion/bash_completion\n"
	addLayer(t, repo, "tools", "services:\n  developer-basic:\n    from: module.developer.basic\n")
	path := filepath.Join(repo, "caspian", "image", "Containerfile")
	if err := os.WriteFile(path, []byte(containerfile), 0o644); err != nil {
		t.Fatal(err)
	}
	out, ok := e.timed(t, "-C", repo, "image", "build")
	if !ok || !strings.Contains(out, "Building  caspian/1/ubuntu:26.04") ||
		!strings.Contains(out, "from Caspian's default") ||
		!strings.Contains(out, "Built  organization1/project1:1") {
		t.Fatalf("the first build builds the default base in the build cache:\n%s", lastLines(out, 30))
	}
	out, ok = e.timed(t, "-C", repo, "image", "build", "--force")
	if !ok || strings.Contains(out, "Building  caspian/1/ubuntu:26.04") {
		t.Error("the next build finds caspian/1/ubuntu:26.04 in the build cache")
	}

	// The org's own base: a change builds it again, and the warning on start
	// says the image was built from another base.
	if out, ok := e.run(t, "org", "base", "organization1"); !ok || !strings.Contains(out, "orgs/organization1/base") {
		t.Fatal("org base organization1")
	}
	base := filepath.Join(e.home, ".caspian", "orgs", "organization1", "base", "Containerfile")
	f, err := os.OpenFile(base, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("USER root\nRUN touch /etc/organization1-base\nUSER dev\n")
	_ = f.Close()
	const changed = "warning:  the Containerfile of organization1/project1:1, its build context, the org's base or the " +
		"tools it installs changed"
	if out, ok := e.created(t, "-C", repo, "create", "main"); !ok || !strings.Contains(out, changed) {
		t.Errorf("a changed base is noticed on start:\n%s", out)
	}
	// An image on the base, which has no systemd, takes SSH logins.
	if got := e.inVM(t, "main", "id -un; command -v systemctl || echo no-systemd"); got != "dev\nno-systemd" {
		t.Errorf("SSH to an instance on the base: %q", got)
	}
	if _, ok := e.run(t, "-C", repo, "rm", "main", "--force"); !ok {
		t.Fatal("delete main")
	}
	containerfile = "FROM caspian/1/ubuntu:26.04\nRUN test -e /etc/organization1-base\n"
	if err := os.WriteFile(path, []byte(containerfile), 0o644); err != nil {
		t.Fatal(err)
	}
	out, ok = e.timed(t, "-C", repo, "image", "build", "--force")
	if !ok || !strings.Contains(out, "from the org's") {
		t.Errorf("the org's own base is built and used:\n%s", lastLines(out, 30))
	}

	// Without the cache, the base is built again too.
	out, ok = e.timed(t, "-C", repo, "image", "build", "--force", "--no-cache")
	if !ok || !strings.Contains(out, "Building  caspian/1/ubuntu:26.04") || strings.Contains(out, "Using cache") {
		t.Errorf("--no-cache builds the base again:\n%s", lastLines(out, 30))
	}
}
