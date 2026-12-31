// System tests of the memory balance.
//
// These tests need KVM and run on the test machine. They start and stop instances and an image
// build under a small limits.memory, and check what each instance is given: the developer's case of
// a large instance that lends its unused memory, a refusal, two starts at the same time, a start
// that needs all that a running instance can give, a start beside a running build, a guest that
// reports false numbers, and an instance that takes memory back from its balloon.
package test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"caspian/internal/vm/cloudhypervisor"
)

// gigabyte is 1 GB in bytes.
const gigabyte = int64(1) << 30

// balanceEnv is a test's environment with the helpers of the balance tests.
type balanceEnv struct {
	env
	t    *testing.T
	repo string
}

// newBalance sets up a project whose main instance has 8 GB, of which 2 GB at least, under a
// limit of 8 GB.
func newBalance(t *testing.T) balanceEnv {
	e := setup(t)
	b := balanceEnv{env: e, t: t, repo: copyProject(t, e)}
	addLayer(t, b.repo, "memory", "resources:\n  memory: 8GB\n  memory_min: 2GB\n")
	return b
}

// memory returns what an instance has now and what it was given, from its hypervisor.
func (b balanceEnv) memory(instance string) (has, given int64) {
	b.t.Helper()
	runDir := filepath.Join(b.runDir, "caspian", "organization1", "project1", instance)
	has, given, err := (&cloudhypervisor.Backend{}).Attach(runDir).Memory()
	if err != nil {
		b.t.Fatalf("the memory of %s: %v", instance, err)
	}
	return has, given
}

// settled waits until an instance has what it was given, or 30 s, and returns what it was given.
func (b balanceEnv) settled(instance string) int64 {
	b.t.Helper()
	var has, given int64
	for start := time.Now(); time.Since(start) < 30*time.Second; time.Sleep(200 * time.Millisecond) {
		if has, given = b.memory(instance); has == given {
			return given
		}
	}
	b.t.Errorf("%s has %d MB and was given %d MB after 30 s", instance, has>>20, given>>20)
	return given
}

// caspian runs caspian in the project and fails the test when the command fails.
func (b balanceEnv) caspian(args ...string) string {
	b.t.Helper()
	out, ok := b.timed(b.t, append([]string{"-C", b.repo}, args...)...)
	if !ok {
		b.t.Fatalf("caspian %s: %s", strings.Join(args, " "), out)
	}
	return out
}

// started creates an instance and starts it in the background.
func (b balanceEnv) started(name string) {
	b.t.Helper()
	b.caspian("create", name)
	b.caspian("start", name)
}

// hold starts a program in an instance that holds this many GB, and waits until it does.
func (b balanceEnv) hold(instance string, gb int) {
	b.t.Helper()
	b.inVM(b.t, instance, `setsid nohup python3 -c "import time; b = [bytearray(b'x') * (64 << 20) for i in range(`+
		strconv.Itoa(gb*16)+`)]; open('/tmp/holding', 'w').close(); time.sleep(900)" >/dev/null 2>&1 < /dev/null &`)
	for start := time.Now(); time.Since(start) < 120*time.Second; time.Sleep(time.Second) {
		if b.inVM(b.t, instance, "test -e /tmp/holding && echo yes || echo no") == "yes" {
			return
		}
	}
	b.t.Fatalf("the program in %s did not take its %d GB", instance, gb)
}

// noSwap switches an instance's swap off. Its guest then takes memory back from its balloon when
// it needs more than it was given, as an instance does whose swap is full.
func (b balanceEnv) noSwap(instance string) {
	b.t.Helper()
	out := b.inVM(b.t, instance, "sudo swapoff $(awk 'NR==2 {print $1}' /proc/swaps) && grep -c /dev /proc/swaps; true")
	if out != "0" {
		b.t.Fatalf("the swap of %s is still on: %q", instance, out)
	}
}

// alive says how many python programs run in an instance, and how many programs its kernel
// killed for memory.
func (b balanceEnv) alive(instance string) string {
	b.t.Helper()
	return b.inVM(b.t, instance, "pgrep -x python3 | wc -l; sudo dmesg | grep -c 'Killed process'; true")
}

// TestMemoryBalance is the developer's case, scaled to the test machine: an instance with all of
// limits.memory lends what it does not use to an image build and to a second instance, and has
// it back when they stop.
func TestMemoryBalance(t *testing.T) {
	b := newBalance(t)
	declareInstance(t, b.repo, "instance1", "resources:\n  memory: 2GB\n  memory_min: 1GB\n")
	b.started("main")
	if given := b.settled("main"); given != 8*gigabyte {
		t.Fatalf("alone, main is given %d MB, want its 8 GB", given>>20)
	}
	// 4 GB of files stay in main's file cache.
	b.inVM(t, "main", "head -c 4G /dev/urandom > /work/big && sync")
	_, full := footprint(t, filepath.Join(b.runDir, "caspian", "organization1", "project1", "main"))

	// An image build: the builder VM gets memory while it runs. The new version leaves main, on
	// the first one, running.
	config := filepath.Join(b.repo, "caspian.yaml")
	data, _ := os.ReadFile(config)
	bumped := strings.Replace(string(data), `"project1:1"`, `"project1:2"`, 1)
	if err := os.WriteFile(config, []byte(bumped), 0o644); err != nil {
		t.Fatal(err)
	}
	lowest := 8 * gigabyte
	done := make(chan struct{})
	var watch sync.WaitGroup
	watch.Add(1)
	go func() {
		defer watch.Done()
		for {
			select {
			case <-done:
				return
			case <-time.After(100 * time.Millisecond):
				if _, given := b.memory("main"); given < lowest {
					lowest = given
				}
			}
		}
	}()
	b.caspian("image", "build")
	close(done)
	watch.Wait()
	if lowest > 7*gigabyte {
		t.Errorf("during the build main was given %d MB at the lowest, want 7 GB at most", lowest>>20)
	}
	if given := b.settled("main"); given != 8*gigabyte {
		t.Errorf("after the build, main is given %d MB, want its 8 GB again", given>>20)
	}
	t.Logf("BALANCE during the build main was given %d MB at the lowest", lowest>>20)

	// A second instance: it gets its 2 GB, and main the other 6 GB. Right after the start, main's
	// balloon may still be filling: status does not mark that as holding more than it was given.
	b.started("instance1")
	if out, _ := b.run(t, "-C", b.repo, "status"); strings.Contains(out, "(given") {
		t.Errorf("status marks no instance right after a start:\n%s", out)
	}
	if given := b.settled("main"); given != 6*gigabyte {
		t.Errorf("beside instance1, main is given %d MB, want 6 GB", given>>20)
	}
	if given := b.settled("instance1"); given != 2*gigabyte {
		t.Errorf("instance1 is given %d MB, want its 2 GB", given>>20)
	}
	_, squeezed := footprint(t, filepath.Join(b.runDir, "caspian", "organization1", "project1", "main"))
	t.Logf("BALANCE main holds %d MB on the host with its file cache, and %d MB beside instance1", full, squeezed)
	out, _ := b.run(t, "-C", b.repo, "status")
	if !regexp.MustCompile(`main\s.*6 GB of 8 GB`).MatchString(out) {
		t.Errorf("status shows what main has now of its 8 GB:\n%s", out)
	}
	if out, _ := b.run(t, "-C", b.repo, "status", "main"); !strings.Contains(out, "occupied of 6 GB · recommended 8 GB") {
		t.Errorf("the card of main shows what it occupies of the memory it has now:\n%s", out)
	}
	if got := b.inVM(t, "main", "wc -c < /work/big"); got != "4294967296" {
		t.Errorf("main's file is whole after its cache was taken: %q bytes", got)
	}

	b.caspian("stop", "instance1")
	if given := b.settled("main"); given != 8*gigabyte {
		t.Errorf("after instance1 stopped, main is given %d MB, want its 8 GB again", given>>20)
	}
}

// TestMemoryBalanceRefusal starts an instance beside one that occupies nearly everything, beside
// one that leaves just enough, and two instances at the same time.
func TestMemoryBalanceRefusal(t *testing.T) {
	b := newBalance(t)
	declareInstance(t, b.repo, "instance1", "resources:\n  memory: 2GB\n  memory_min: 1GB\n")
	declareInstance(t, b.repo, "instance2", "resources:\n  memory: 2GB\n  memory_min: 1GB\n")
	b.started("main")
	b.hold("main", 7)

	// main occupies more than 7 GB and keeps them: less than 1 GB is left.
	b.caspian("create", "instance1")
	b.caspian("create", "instance2")
	out, ok := b.run(t, "-C", b.repo, "start", "instance1")
	wanted := regexp.MustCompile(`organization1\.project1\.instance1 needs at least 1GB \(its memory_min\), but only ` +
		`\d+MB of limits\.memory \(8GB\) is free or can be freed\. Running now:\n\s+organization1\.project1\.main\s+` +
		`has 8GB, occupies 7\d\d\dMB`)
	if ok || !wanted.MatchString(out) || !strings.Contains(out, "smaller resources.memory_min") {
		t.Errorf("a start beside an instance that occupies nearly everything is refused, with what runs:\n%s", out)
	}
	if _, given := b.memory("main"); given != 8*gigabyte {
		t.Errorf("the refused start left main %d MB, want its 8 GB", given>>20)
	}
	if got := b.alive("main"); got != "1\n0" {
		t.Errorf("main's program runs and nothing was killed: %q", got)
	}
	if out, _ := b.run(t, "-C", b.repo, "status"); strings.Count(out, "running") != 1 {
		t.Errorf("the refused instance does not run:\n%s", out)
	}

	// With 6 GB occupied, the start fits: main keeps what it occupies, without 1 GB above it,
	// and nothing in it is killed.
	b.inVM(t, "main", "pkill -x python3; while pgrep -x python3 >/dev/null; do sleep 0.2; done; rm /tmp/holding; sleep 2")
	b.hold("main", 6)
	b.caspian("start", "instance1")
	_, main := b.memory("main")
	_, first := b.memory("instance1")
	t.Logf("BALANCE beside a main that occupies 6 GB, main is given %d MB and instance1 %d MB", main>>20, first>>20)
	if first < gigabyte || main < 6*gigabyte || main+first > 8*gigabyte {
		t.Errorf("instance1 is given %d MB and main %d MB: want 1 GB at least, what main occupies, and 8 GB together",
			first>>20, main>>20)
	}
	if got := b.alive("main"); got != "1\n0" {
		t.Errorf("main's program runs and nothing was killed: %q", got)
	}
	b.caspian("stop", "instance1")

	// Without the program, two instances start at the same time: both get their 2 GB.
	b.inVM(t, "main", "pkill -x python3; while pgrep -x python3 >/dev/null; do sleep 0.2; done; sleep 2")
	var starts sync.WaitGroup
	results := make([]bool, 2)
	for i, name := range []string{"instance1", "instance2"} {
		starts.Add(1)
		go func() {
			defer starts.Done()
			_, results[i] = b.run(t, "-C", b.repo, "start", name)
		}()
	}
	starts.Wait()
	if !results[0] || !results[1] {
		t.Fatalf("two starts at the same time: %v", results)
	}
	main, first = b.settled("main"), b.settled("instance1")
	second := b.settled("instance2")
	if first != 2*gigabyte || second != 2*gigabyte || main != 4*gigabyte {
		t.Errorf("main, instance1 and instance2 are given %d, %d and %d MB, want 4, 2 and 2 GB", main>>20, first>>20,
			second>>20)
	}
}

// TestMemoryBalanceUntrustedGuest is the attack test of the guest's numbers: root in a VM makes
// its guest report false memory numbers. No program is killed, no other start is harmed beyond
// a refusal, and the VM never gets more than its recommended memory.
func TestMemoryBalanceUntrustedGuest(t *testing.T) {
	b := newBalance(t)
	addLayer(t, b.repo, "memory", "resources:\n  memory: 6GB\n  memory_min: 1GB\n")
	declareInstance(t, b.repo, "instance1", "resources:\n  memory: 2GB\n  memory_min: 2GB\n")
	b.started("main")
	// With its swap, main would free the 3 GB that it occupies: the lie would cost it only time.
	b.noSwap("main")
	b.hold("main", 3)
	// fake makes the guest report a file in place of /proc/meminfo, with one line changed.
	fake := func(sed string) {
		b.inVM(t, "main", "sudo umount /proc/meminfo 2>/dev/null; sed '"+sed+"' /proc/meminfo > /tmp/meminfo && "+
			"sudo mount --bind /tmp/meminfo /proc/meminfo")
	}

	// The guest says that it occupies nothing, while its program holds 3 GB. Under 5 GB, a start
	// that needs 2 GB would leave main 3 GB, less than it occupies: main does not free them, and
	// the start is refused. Nothing is killed, and main has its memory back.
	fake(`s/^MemAvailable:.*/MemAvailable: 6000000 kB/`)
	writeHostFile(t, b.home, "5GB", "")
	start := time.Now()
	b.caspian("create", "instance1")
	out, ok := b.run(t, "-C", b.repo, "start", "instance1")
	if ok || !strings.Contains(out, "did not free") {
		t.Errorf("a start that a lying guest cannot make room for is refused:\n%s", out)
	}
	t.Logf("BALANCE the refusal came after %.1f s", time.Since(start).Seconds())
	if got := b.alive("main"); got != "1\n0" {
		t.Errorf("main's program runs and nothing was killed: %q", got)
	}
	if given := b.settled("main"); given != 6*gigabyte {
		t.Errorf("after the refusal, main is given %d MB, want its 6 GB back", given>>20)
	}

	// The guest says that it occupies everything: it keeps its 6 GB and never more, so a start
	// that needs 2 GB fits under 8 GB and is refused under 7 GB.
	fake(`s/^MemAvailable:.*/MemAvailable: 0 kB/`)
	writeHostFile(t, b.home, "7GB", "")
	if out, ok := b.run(t, "-C", b.repo, "start", "instance1"); ok || !strings.Contains(out, "is free or can be freed") {
		t.Errorf("beside a guest that claims all its memory, a start that does not fit is refused:\n%s", out)
	}
	writeHostFile(t, b.home, "8GB", "")
	b.caspian("start", "instance1")
	if _, given := b.memory("main"); given != 6*gigabyte {
		t.Errorf("a guest that claims all its memory is given %d MB, want its 6 GB and no more", given>>20)
	}
	b.caspian("stop", "instance1")

	// The guest reports numbers that cannot be true: it gives nothing, and the start beside it
	// works as with a silent guest.
	fake(`s/^MemTotal:.*/MemTotal: 99999999999 kB/`)
	b.caspian("start", "instance1")
	if _, given := b.memory("main"); given != 6*gigabyte {
		t.Errorf("a guest with impossible numbers is given %d MB, want its 6 GB", given>>20)
	}
	if got := b.alive("main"); got != "1\n0" {
		t.Errorf("main's program runs and nothing was killed: %q", got)
	}
}

// TestMemoryBalanceTakesBack fills an instance past what the balance gave it: the instance takes
// memory back from its balloon, its program is not killed, and status and the log say so.
func TestMemoryBalanceTakesBack(t *testing.T) {
	b := newBalance(t)
	addLayer(t, b.repo, "memory", "resources:\n  memory: 6GB\n  memory_min: 1GB\n")
	declareInstance(t, b.repo, "instance1", "resources:\n  memory: 4GB\n  memory_min: 4GB\n")
	b.started("main")
	b.started("instance1")
	if given := b.settled("main"); given != 4*gigabyte {
		t.Fatalf("beside instance1, main is given %d MB, want 4 GB", given>>20)
	}
	b.noSwap("main")
	// A program takes 5 GB in an instance that was given 4 GB.
	start := time.Now()
	out := b.inVM(t, "main", `timeout 300 python3 -c "
b = [bytearray(b'x') * (64 << 20) for i in range(80)]
print('took 5 GB')
" 2>&1 | tail -1`)
	t.Logf("BALANCE a program took 5 GB in an instance with 4 GB in %.1f s: %s", time.Since(start).Seconds(), out)
	if out != "took 5 GB" || !strings.HasSuffix(b.alive("main"), "\n0") {
		t.Errorf("the program got its memory and nothing was killed: %q, %q", out, b.alive("main"))
	}
	has, given := b.memory("main")
	if has <= given+gigabyte/2 || has > 6*gigabyte {
		t.Errorf("main has %d MB and was given %d MB: want more than it was given, and 6 GB at most", has>>20, given>>20)
	}
	if out, _ := b.run(t, "-C", b.repo, "status"); !regexp.MustCompile(`main\s.*GB.* \(given 4 GB\)`).MatchString(out) {
		t.Errorf("status marks the instance that holds more than it was given:\n%s", out)
	}
	// The next balance counts main at what it has, and writes it to main's log.
	b.caspian("stop", "instance1")
	if out, _ := b.run(t, "-C", b.repo, "logs", "main"); !strings.Contains(out, "== memory balance") ||
		!regexp.MustCompile(`organization1\.project1\.main holds \d+MB, more than the 4GB it was given`).MatchString(out) {
		t.Errorf("the log of main says that it held more than it was given:\n%s", lastLines(out, 8))
	}
	if given := b.settled("main"); given != 6*gigabyte {
		t.Errorf("alone again, main is given %d MB, want its 6 GB", given>>20)
	}
}

// canGive returns what a running instance can give: what its guest calls available, with what
// its balloon holds.
func (b balanceEnv) canGive(instance string) int64 {
	b.t.Helper()
	out := b.inVM(b.t, instance,
		"awk '/MemAvailable/ {print $2}' /proc/meminfo; awk '/nr_balloon_pages/ {print $2}' /proc/vmstat")
	fields := strings.Fields(out)
	if len(fields) != 2 {
		b.t.Fatalf("the memory of %s: %q", instance, out)
	}
	kb, _ := strconv.ParseInt(fields[0], 10, 64)
	pages, _ := strconv.ParseInt(fields[1], 10, 64)
	return kb<<10 + pages*4096
}

// TestMemoryBalanceExactFit starts an instance that needs all that a running one can give. The
// start fits and leaves the running instance what it occupies, with nothing above it; nothing in
// it is killed. A start that needs more than that is refused at once.
func TestMemoryBalanceExactFit(t *testing.T) {
	b := newBalance(t)
	declareInstance(t, b.repo, "instance1", "resources:\n  memory: 1GB\n  memory_min: 1GB\n")
	b.started("main")
	b.caspian("create", "instance1")
	b.inVM(t, "main", "head -c 1G /dev/urandom > /work/big && sync")
	b.hold("main", 5)
	time.Sleep(3 * time.Second)

	// 32 MB less than main can give, because what a guest occupies moves by a few MB between
	// this look and the balance's own.
	needs := b.canGive("main")>>20 - 32
	declareInstance(t, b.repo, "instance1", fmt.Sprintf("resources:\n  memory: %dMB\n  memory_min: %dMB\n", needs, needs))
	start := time.Now()
	b.caspian("start", "instance1")
	took := time.Since(start).Seconds()
	_, main := b.memory("main")
	_, first := b.memory("instance1")
	t.Logf("BALANCE a start that needs %d MB of the %d MB main can give took %.1f s: main is given %d MB; in main: %s",
		needs, needs+32, took, main>>20, b.inVM(t, "main", "free -m | sed -n 2p"))
	if first != needs<<20 || main+first > 8*gigabyte {
		t.Errorf("instance1 is given %d MB and main %d MB: want %d MB, and 8 GB together", first>>20, main>>20, needs)
	}
	if got := b.alive("main"); got != "1\n0" {
		t.Errorf("main's program runs and nothing was killed: %q", got)
	}
	b.caspian("stop", "instance1")
	b.settled("main")

	// 256 MB more than main can give: refused at once, not after a wait for memory.
	needs = b.canGive("main")>>20 + 256
	declareInstance(t, b.repo, "instance1", fmt.Sprintf("resources:\n  memory: %dMB\n  memory_min: %dMB\n", needs, needs))
	start = time.Now()
	out, ok := b.run(t, "-C", b.repo, "start", "instance1")
	if ok || !strings.Contains(out, "needs at least") || time.Since(start) > 2*time.Second {
		t.Errorf("a start that needs more than main can give is refused at once (%.1f s):\n%s",
			time.Since(start).Seconds(), out)
	}
	if got := b.alive("main"); got != "1\n0" {
		t.Errorf("main's program runs and nothing was killed: %q", got)
	}
}

// TestMemoryBalanceBesideABuild starts an instance while an image build runs. The builder VM
// says what it occupies, as an instance does, so it gives the memory that it does not use.
func TestMemoryBalanceBesideABuild(t *testing.T) {
	b := newBalance(t)
	declareInstance(t, b.repo, "instance1", "resources:\n  memory: 2GB\n  memory_min: 1GB\n")
	b.started("main")
	b.caspian("create", "instance1")
	// A new image version, built without the cache, so that the build lasts. main and instance1
	// stay on the first version.
	config := filepath.Join(b.repo, "caspian.yaml")
	data, _ := os.ReadFile(config)
	bumped := strings.Replace(string(data), `"project1:1"`, `"project1:2"`, 1)
	if err := os.WriteFile(config, []byte(bumped), 0o644); err != nil {
		t.Fatal(err)
	}
	built := make(chan bool, 1)
	go func() {
		_, ok := b.run(t, "-C", b.repo, "image", "build", "--no-cache")
		built <- ok
	}()
	// The builder runs once main was given less.
	for start := time.Now(); ; time.Sleep(200 * time.Millisecond) {
		if _, given := b.memory("main"); given < 8*gigabyte {
			break
		}
		if time.Since(start) > 60*time.Second {
			t.Fatal("the build did not start in 60 s")
		}
	}
	time.Sleep(4 * time.Second) // the builder's guest has booted
	builderRun := filepath.Join(b.runDir, "caspian", "organization1", "_builds", "project1")
	builder := (&cloudhypervisor.Backend{}).Attach(builderRun)
	_, before, err := builder.Memory()
	if err != nil {
		t.Fatalf("the builder's memory: %v", err)
	}
	b.caspian("start", "instance1")
	_, after, err := builder.Memory()
	if err != nil {
		t.Fatalf("the builder's memory after the start: %v", err)
	}
	_, first := b.memory("instance1")
	t.Logf("BALANCE beside a running build: the builder was given %d MB, and %d MB after instance1 started with %d MB",
		before>>20, after>>20, first>>20)
	// A builder that gave nothing would keep what it had, and leave instance1 1.5 GB.
	if after >= before || first < 7*gigabyte/4 {
		t.Errorf("the builder gives memory to the start: it was given %d MB, then %d MB, and instance1 %d MB",
			before>>20, after>>20, first>>20)
	}
	if !<-built {
		t.Error("the build beside the start works")
	}
	if given := b.settled("main"); given != 6*gigabyte {
		t.Errorf("after the build, beside instance1, main is given %d MB, want 6 GB", given>>20)
	}
}
