//go:build linux

// The performance suite.
//
// These tests need KVM and run on the test machine; the results go to ~/caspian-work/perf/<time>/
// there.
//
// Key responsibilities:
//
//   - Disk and network: test/perf/perf.sh measures them on the host and inside an instance.
//   - Times: `start`, and image builds against the same work on the host: a cold build with an empty
//     build cache against `podman build --no-cache`, and a cached one; and an interactive login
//     with the welcome against one without it, which may take at most 0.1 s more.
//   - The memory balance: what it adds to a start, a stop, `status` and `caspian shell` on a
//     stopped instance, and the disks of an instance after a balance took memory from it.
package test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"caspian/internal/vm/cloudhypervisor"
)

func TestPerformance(t *testing.T) {
	e := setup(t)
	results := filepath.Join(os.Getenv("HOME"), "caspian-work", "perf", time.Now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(results, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Logf("results in %s", results)
	save := func(name, text string) {
		if err := os.WriteFile(filepath.Join(results, name), []byte(text), 0o600); err != nil {
			t.Error(err)
		}
	}
	// Image builds: cold, with a build cache of its own, then cached.
	e.cache = filepath.Join(e.home, "cache")
	repo := copyProject(t, e)
	folder := fmt.Sprintf("perf-%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Join(e.cache, "caspian", "organization1", folder)) })
	addLayer(t, repo, "perf", "mounts:\n  folders: [$cache/"+folder+":/cache/perf]\n"+
		"services:\n  perf:\n    network:\n      allow: [cloud-images.ubuntu.com]\n")
	var lines []string
	timed := func(name string, args ...string) {
		start := time.Now()
		if _, ok := e.run(t, args...); !ok {
			t.Fatalf("%s failed", name)
		}
		lines = append(lines, fmt.Sprintf("%-28s %12.1f  s", name, time.Since(start).Seconds()))
	}
	timed("build-cold", "-C", repo, "image", "build")
	timed("build-cached", "-C", repo, "image", "build", "--force")
	start := time.Now()
	// The same build context as Caspian's: the Containerfile's folder, image/.
	podman := exec.Command("podman", "build", "--no-cache", "-q", "-t", "caspian-perf-baseline",
		filepath.Join(repo, "caspian", "image"))
	if out, err := podman.CombinedOutput(); err != nil {
		t.Errorf("podman build: %v %s", err, lastLines(string(out), 5))
	}
	lines = append(lines, fmt.Sprintf("%-28s %12.1f  s", "build-cold-podman-host", time.Since(start).Seconds()))
	_ = exec.Command("podman", "rmi", "-f", "caspian-perf-baseline").Run()
	timed("create", "-C", repo, "create", "main", "--create-mount-folders")
	// The first start formats the disks; the second is the start of every day.
	timed("start-first", "-C", repo, "start", "main")
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Fatal("stop main")
	}
	timed("start-existing", "-C", repo, "start", "main")
	// An interactive login, the median of five, with the welcome and without
	// it (~/.hushlogin).
	login := func() float64 {
		var times []float64
		for range 5 {
			start := time.Now()
			ssh := e.sshCommand("organization1.project1.main.caspian", "bash -lic true", "-tt", "-o", "LogLevel=ERROR")
			if out, err := ssh.CombinedOutput(); err != nil {
				t.Errorf("login: %v %s", err, out)
			}
			times = append(times, time.Since(start).Seconds())
		}
		slices.Sort(times)
		return times[len(times)/2]
	}
	welcome := login()
	e.inVM(t, "main", "touch ~/.hushlogin")
	without := login()
	e.inVM(t, "main", "rm ~/.hushlogin")
	lines = append(lines, fmt.Sprintf("%-28s %12.2f  s", "login-welcome", welcome),
		fmt.Sprintf("%-28s %12.2f  s", "login-without-welcome", without))
	if welcome-without > 0.1 {
		t.Errorf("the welcome makes a login %.2f s longer; the target is at most 0.1 s", welcome-without)
	}
	save("instances.txt", strings.Join(lines, "\n")+"\n")

	// Disk and network: the host, then the VM.
	script, err := os.ReadFile(filepath.Join("perf", "perf.sh"))
	if err != nil {
		t.Fatal(err)
	}
	host := exec.Command("bash", "perf/perf.sh", filepath.Join(e.home, "perf-host"))
	hostOut, err := host.CombinedOutput()
	if err != nil {
		t.Fatalf("perf.sh on the host: %v\n%s", err, hostOut)
	}
	save("host.txt", string(hostOut))
	vmOut, stderr, code := e.shell(t, repo, string(script), "main", "--", "bash", "-s", "--", "/work", "/cache/perf")
	save("vm.txt", vmOut)
	save("vm-stderr.txt", stderr)
	if code != 0 {
		t.Fatalf("perf.sh in the VM: exit %d\n%s%s", code, vmOut, stderr)
	}
	compareOut, err := exec.Command("bash", "perf/perf.sh", "--compare", filepath.Join(results, "host.txt"),
		filepath.Join(results, "vm.txt")).CombinedOutput()
	if err != nil {
		t.Fatalf("compare: %v %s", err, compareOut)
	}
	save("compare.txt", string(compareOut))
	t.Logf("instances and builds:\n%s\nhost:\n%s\nVM:\n%s\ncompared:\n%s", strings.Join(lines, "\n"), hostOut,
		vmOut, compareOut)
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Error("stop main")
	}
}

// TestPerformanceOfTheBalance measures what the memory balance adds to a start, a stop and
// `caspian status`: a start whose minimum of 1 GB
// comes from another instance's file cache, a stop after which another instance has its memory
// back, and status with three running instances. It also measures what the developer sees most:
// `caspian shell` on a stopped instance, until its command ends, with nothing to free and with
// 1 GB to free.
func TestPerformanceOfTheBalance(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	addLayer(t, repo, "memory", "resources:\n  memory: 6GB\n  memory_min: 1GB\n")
	declareInstance(t, repo, "instance1", "resources:\n  memory: 2GB\n  memory_min: 2GB\n")
	declareInstance(t, repo, "instance2", "resources:\n  memory: 1GB\n")
	// seconds runs a command and returns how long it took.
	seconds := func(args ...string) float64 {
		t.Helper()
		start := time.Now()
		if out, ok := e.run(t, append([]string{"-C", repo}, args...)...); !ok {
			t.Fatalf("caspian %s: %s", strings.Join(args, " "), out)
		}
		return time.Since(start).Seconds()
	}
	// median runs a command five times and returns the median time.
	median := func(args ...string) float64 {
		var times []float64
		for range 5 {
			times = append(times, seconds(args...))
		}
		slices.Sort(times)
		return times[2]
	}
	statusStopped := median("status")
	for _, name := range []string{"main", "instance1", "instance2"} {
		seconds("create", name)
	}
	seconds("start", "main")
	seconds("start", "instance1")
	alone := seconds("stop", "instance1")

	// Under 8 GB, main keeps its 6 GB beside instance1: the start frees nothing, and the stop
	// gives nothing back.
	nothing := seconds("start", "instance1")
	stopNothing := seconds("stop", "instance1")
	shellNothing := seconds("shell", "instance1", "--", "true")
	e.waitState(t, "instance1", "stopped")

	// Under 7 GB, with 4.5 GB of files in main's cache, instance1's 2 GB need 1 GB of them.
	e.inVM(t, "main", "head -c 4608M /dev/urandom > /work/big && sync")
	writeHostFile(t, e.home, "7GB", "")
	frees := seconds("start", "instance1")
	stopGives := seconds("stop", "instance1")
	// The files are in main's cache again for the shell.
	e.inVM(t, "main", "cat /work/big > /dev/null")
	shellFrees := seconds("shell", "instance1", "--", "true")
	e.waitState(t, "instance1", "stopped")

	writeHostFile(t, e.home, "9GB", "")
	seconds("start", "instance1")
	seconds("start", "instance2")
	statusRunning := median("status")

	lines := []string{
		fmt.Sprintf("%-34s %8.2f  s", "start-frees-nothing", nothing),
		fmt.Sprintf("%-34s %8.2f  s", "start-frees-1GB-of-file-cache", frees),
		fmt.Sprintf("%-34s %8.2f  s", "stop-alone", alone),
		fmt.Sprintf("%-34s %8.2f  s", "stop-beside-another", stopNothing),
		fmt.Sprintf("%-34s %8.2f  s", "stop-gives-1GB-back", stopGives),
		fmt.Sprintf("%-34s %8.2f  s", "status-nothing-running", statusStopped),
		fmt.Sprintf("%-34s %8.2f  s", "status-three-running", statusRunning),
		fmt.Sprintf("%-34s %8.2f  s", "shell-on-a-stopped-instance", shellNothing),
		fmt.Sprintf("%-34s %8.2f  s", "shell-that-frees-1GB", shellFrees),
	}
	t.Logf("PERFORMANCE of the balance:\n%s", strings.Join(lines, "\n"))
	if frees-nothing > 1 {
		t.Errorf("a start that frees 1 GB takes %.2f s more than one that frees nothing; the target is at most 1 s",
			frees-nothing)
	}
	if stopGives-alone > 0.2 {
		t.Errorf("a stop that gives memory back takes %.2f s more than a stop alone; the target is at most 0.2 s",
			stopGives-alone)
	}
	if shellNothing > 1.5 {
		t.Errorf("a shell on a stopped instance takes %.2f s; the target is at most 1.5 s", shellNothing)
	}
	if shellFrees-shellNothing > 1 {
		t.Errorf("a shell that frees 1 GB takes %.2f s more than one that frees nothing; the target is at most 1 s",
			shellFrees-shellNothing)
	}
	if statusRunning-statusStopped > 0.1 {
		t.Errorf("status with three running instances takes %.2f s more than with none; the target is at most 0.1 s",
			statusRunning-statusStopped)
	}
}

// TestPerformanceAfterABalance measures an instance's disks after a balance took 2 GB from it
// and gave them back: the first touch of memory that a VM gave back is slow, mostly in an
// instance with a shared folder. It runs the disk part of perf.sh three times in the instance: at
// first, again, and after the balance. The numbers are reported and have no target.
func TestPerformanceAfterABalance(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	folder := fmt.Sprintf("perf-%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Join(e.cache, "caspian", "organization1", folder)) })
	addLayer(t, repo, "perf", "resources:\n  memory: 6GB\n  memory_min: 1GB\n"+
		"mounts:\n  folders: [$cache/"+folder+":/cache/perf]\n")
	declareInstance(t, repo, "instance1", "resources:\n  memory: 2GB\n  memory_min: 2GB\n")
	writeHostFile(t, e.home, "6GB", "")
	for _, args := range [][]string{{"create", "main", "--create-mount-folders"}, {"start", "main"},
		{"create", "instance1"}} {
		if out, ok := e.run(t, append([]string{"-C", repo}, args...)...); !ok {
			t.Fatalf("caspian %s: %s", strings.Join(args, " "), out)
		}
	}
	script, err := os.ReadFile(filepath.Join("perf", "perf.sh"))
	if err != nil {
		t.Fatal(err)
	}
	// pass runs the disk measurements in main and returns each result by its name.
	var names []string
	pass := func() map[string]float64 {
		out, stderr, code := e.shell(t, repo, string(script), "main", "--", "bash", "-s", "--", "--disk-only", "/work",
			"/cache/perf")
		if code != 0 {
			t.Fatalf("perf.sh in the VM: exit %d\n%s%s", code, out, stderr)
		}
		values := map[string]float64{}
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) < 3 {
				continue
			}
			var value float64
			if _, err := fmt.Sscan(fields[1], &value); err != nil {
				continue
			}
			names = append(names, fields[0]+" "+strings.Join(fields[2:], " "))
			values[fields[0]] = value
		}
		return values
	}
	first := pass()
	again := pass()

	// The balance: instance1 takes 2 GB from main, and gives them back when it stops.
	runDir := filepath.Join(e.runDir, "caspian", "organization1", "project1", "main")
	given := func() int64 {
		_, given, err := (&cloudhypervisor.Backend{}).Attach(runDir).Memory()
		if err != nil {
			t.Fatalf("the memory of main: %v", err)
		}
		return given
	}
	if out, ok := e.run(t, "-C", repo, "start", "instance1"); !ok {
		t.Fatalf("start instance1: %s", out)
	}
	if got := given(); got != 4<<30 {
		t.Errorf("beside instance1, main is given %d MB, want 4 GB", got>>20)
	}
	time.Sleep(5 * time.Second)
	if out, ok := e.run(t, "-C", repo, "stop", "--now", "instance1"); !ok {
		t.Fatalf("stop instance1: %s", out)
	}
	if got := given(); got != 6<<30 {
		t.Errorf("after instance1 stopped, main is given %d MB, want its 6 GB", got>>20)
	}
	after := pass()

	lines := []string{fmt.Sprintf("%-28s %10s %10s %14s  after / again", "measurement", "first", "again", "after balance")}
	seen := map[string]bool{}
	for _, entry := range names {
		name, unit, _ := strings.Cut(entry, " ")
		if seen[name] || again[name] == 0 {
			continue
		}
		seen[name] = true
		lines = append(lines, fmt.Sprintf("%-28s %10g %10g %14g  %7.0f%%  %s", name, first[name], again[name], after[name],
			100*after[name]/again[name], unit))
	}
	t.Logf("PERFORMANCE after a balance took 2 GB from main and gave them back:\n%s", strings.Join(lines, "\n"))
	if _, ok := e.run(t, "-C", repo, "stop", "--now", "main"); !ok {
		t.Error("stop main")
	}
}
