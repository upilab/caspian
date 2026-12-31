// System tests of an instance that runs out of memory.
//
// These tests need KVM and run on the test machine. An instance whose programs fill its memory
// must go on answering: it gets the memory that an idle instance does not use, it uses its swap
// when no instance can give, and when its memory and its swap are full, its kernel kills the
// largest program within seconds. Before the kernel had its protection, such an instance answered
// nothing for minutes. In each test, programs keep the pages of a file in use, as the code of large
// programs is, and one program grows.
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
)

// keepProgram reads random pages of /work/keep.bin for as long as it runs, and writes how many
// it read in each second to its log.
const keepProgram = `
import mmap, random, sys, time
f = open('/work/keep.bin', 'rb')
m = mmap.mmap(f.fileno(), 0, prot=mmap.PROT_READ)
pages = len(m) // 4096
log = open(sys.argv[1], 'w')
count, start = 0, time.time()
while True:
    m[random.randrange(pages) * 4096]
    count += 1
    if count % 50 == 0 and time.time() - start >= 1:
        log.write('%d\n' % (count / (time.time() - start)))
        log.flush()
        count, start = 0, time.time()
`

// growProgram takes memory, 64 MB each second, until it has the MB of its argument, and writes
// "done" to /tmp/grow.log. Then it keeps the memory in use, or only holds it when its second
// argument is "hold", as a program does with memory that it reads again later.
const growProgram = `
import random, sys, time
chunks = []
while len(chunks) * 32 < int(sys.argv[1]):
    chunks.append(bytearray(b'x') * (32 << 20))
    time.sleep(0.5)
open('/tmp/grow.log', 'w').write('done\n')
if sys.argv[2:] == ['hold']:
    time.sleep(3600)
while True:
    chunk = random.choice(chunks)
    chunk[random.randrange(len(chunk))] = 1
`

// answerLimit is how long an instance may take to answer ssh while it runs out of memory. It
// answered within a second when measured, and not within 90 s before the protection.
const answerLimit = 10 * time.Second

// lowMemory is an instance that runs out of memory, with what the tests measure.
type lowMemory struct {
	balanceEnv
	// mu guards slowest, the slowest answer of ssh so far.
	mu      sync.Mutex
	slowest time.Duration
	// stop ends the looks at ssh.
	stop chan struct{}
	done sync.WaitGroup
}

// ask runs a command in main within a time and returns its output; ok is false when ssh failed
// or did not answer in time. Unlike inVM, a slow answer does not fail the test by itself.
func (l *lowMemory) ask(command string, limit time.Duration) (out string, ok bool) {
	cmd := l.sshCommand("organization1.project1.main.caspian", command, "-o", "LogLevel=ERROR")
	timer := time.AfterFunc(limit, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	data, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(data)), err == nil
}

// number asks main for a number, and returns -1 without an answer.
func (l *lowMemory) number(command string) int {
	out, _ := l.ask(command, time.Minute)
	n, err := strconv.Atoi(out)
	if err != nil {
		return -1
	}
	return n
}

// rate is how many pages the programs that keep the file in use read in a second, together.
func (l *lowMemory) rate() int {
	return l.number("for f in /tmp/keep.*.log; do tail -1 $f; done | awk '{s += $1} END {print s + 0}'")
}

// kills is how many programs main's kernel killed for memory.
func (l *lowMemory) kills() int {
	return l.number("awk '/^oom_kill / {print $2}' /proc/vmstat")
}

// load starts the programs that keep a file of 600 MB in use, waits until they read at their
// full speed, and starts the looks at ssh, one every 2 s. It returns that speed.
func (l *lowMemory) load() int {
	l.t.Helper()
	l.inVM(l.t, "main", "cat > /tmp/keep.py <<'EOF'\n"+keepProgram+"\nEOF\ncat > /tmp/grow.py <<'EOF'\n"+growProgram+
		"\nEOF\nhead -c 600M /dev/urandom > /work/keep.bin && sync")
	for i := range 4 {
		l.inVM(l.t, "main", fmt.Sprintf(
			"setsid nohup python3 /tmp/keep.py /tmp/keep.%d.log >/dev/null 2>&1 < /dev/null &", i))
	}
	time.Sleep(15 * time.Second)
	full := l.rate()
	if full <= 0 {
		l.t.Fatalf("the programs that keep the file in use do not run: %d pages each second", full)
	}
	l.stop = make(chan struct{})
	l.done.Add(1)
	go func() {
		defer l.done.Done()
		for {
			select {
			case <-l.stop:
				return
			case <-time.After(2 * time.Second):
			}
			start := time.Now()
			_, _ = l.ask("true", 90*time.Second)
			l.mu.Lock()
			l.slowest = max(l.slowest, time.Since(start))
			l.mu.Unlock()
		}
	}()
	return full
}

// grow starts the program that takes this many MB; how is "hold" for a program that only holds
// its memory afterwards.
func (l *lowMemory) grow(mb int, how string) {
	l.t.Helper()
	l.inVM(l.t, "main", fmt.Sprintf("setsid nohup python3 /tmp/grow.py %d %s >/dev/null 2>&1 < /dev/null &", mb, how))
}

// took waits until the program that grows has its memory, for 5 minutes at most.
func (l *lowMemory) took() bool {
	for start := time.Now(); time.Since(start) < 5*time.Minute; time.Sleep(2 * time.Second) {
		if out, _ := l.ask("cat /tmp/grow.log 2>/dev/null", time.Minute); out == "done" {
			return true
		}
	}
	return false
}

// answered ends the looks at ssh and fails the test when one answer took too long, or when the
// programs that keep the file in use are much slower than at the start.
func (l *lowMemory) answered(full int) {
	l.t.Helper()
	// The pages that were dropped come back from the disk first.
	time.Sleep(15 * time.Second)
	now := l.rate()
	close(l.stop)
	l.done.Wait()
	l.t.Logf("LOW the slowest answer of ssh took %.1f s; the programs read %d pages each second, %d at the start",
		l.slowest.Seconds(), now, full)
	if l.slowest > answerLimit {
		l.t.Errorf("ssh took %.1f s to answer, want at most %s", l.slowest.Seconds(), answerLimit)
	}
	if now < full/10 {
		l.t.Errorf("the programs read %d pages each second, want at least a tenth of the %d at the start", now, full)
	}
}

// TestMemoryLowUsesItsSwap is the developer's case when no instance can give: an instance that
// was given less than its recommended memory fills it. What it lacks in memory it has in its
// swap, so its program gets all it asks for, nothing is killed, and it answers all the time. The
// swap is a file of this run only.
func TestMemoryLowUsesItsSwap(t *testing.T) {
	l := &lowMemory{balanceEnv: newBalance(t)}
	writeHostFile(t, l.home, "6GB", "")
	addLayer(t, l.repo, "memory", "resources:\n  memory: 4GB\n  memory_min: 1GB\n")
	declareInstance(t, l.repo, "instance1", "resources:\n  memory: 4GB\n  memory_min: 4GB\n")
	l.started("instance1")
	l.started("main")
	given := l.settled("main")
	if given != 2*gigabyte {
		t.Fatalf("beside instance1, main is given %d MB, want 2 GB", given>>20)
	}
	// The swap is as large as what a balance can take from main, and the developer's alone.
	swap := filepath.Join(l.home, "state", "caspian", "organization1", "project1", "main", "swap.img")
	if info, err := os.Stat(swap); err != nil || info.Size() != 3*gigabyte || info.Mode().Perm() != 0o600 {
		t.Fatalf("main's swap has 3 GB and mode 0600: %v %v", info, err)
	}
	full := l.load()
	// With the file and the system, the program needs about 3.3 GB: more than main was given,
	// and less than its recommended memory. It holds its memory and reads it no more.
	l.grow(2200, "hold")
	if !l.took() {
		t.Errorf("the program did not get its 2.2 GB within 5 minutes")
	}
	l.answered(full)
	if kills := l.kills(); kills != 0 {
		t.Errorf("main's kernel killed %d programs, want none: its swap had room", kills)
	}
	swapped := l.number("awk '/^SwapTotal/ {t = $2} /^SwapFree/ {f = $2} END {print int((t - f) / 1024)}' /proc/meminfo")
	t.Logf("LOW main has %d MB in its swap", swapped)
	if swapped < 500 {
		t.Errorf("main has %d MB in its swap, want what it lacks in memory, 500 MB at least", swapped)
	}
	if out, _ := l.run(t, "-C", l.repo, "status", "main"); !strings.Contains(out, " in swap") {
		t.Errorf("the card of main says that it swaps:\n%s", out)
	}
	if out, _ := l.run(t, "-C", l.repo, "status"); !regexp.MustCompile(`main\s.* in swap\)`).MatchString(out) {
		t.Errorf("status marks the instance that swaps:\n%s", out)
	}
	l.caspian("stop", "main")
	if _, err := os.Stat(swap); err == nil {
		t.Errorf("main's swap is still there after its stop")
	}
}

// TestMemoryLowTakesFromAnIdleInstance is the same case beside an instance that can give: the
// balance for a low instance takes the memory that the idle one does not use, and the two
// together stay within limits.memory.
func TestMemoryLowTakesFromAnIdleInstance(t *testing.T) {
	l := &lowMemory{balanceEnv: newBalance(t)}
	writeHostFile(t, l.home, "6GB", "")
	addLayer(t, l.repo, "memory", "resources:\n  memory: 4GB\n  memory_min: 1GB\n")
	declareInstance(t, l.repo, "instance1", "")
	l.started("instance1")
	l.started("main")
	given := l.settled("main")
	if given != 3*gigabyte {
		t.Fatalf("beside instance1, main is given %d MB, want 3 GB", given>>20)
	}
	full := l.load()
	// With the file and the system, the program needs about 3.7 GB.
	l.grow(2600, "")
	if !l.took() {
		t.Errorf("the program did not get its 2.6 GB within 5 minutes")
	}
	l.answered(full)
	if kills := l.kills(); kills != 0 {
		t.Errorf("main's kernel killed %d programs, want none", kills)
	}
	has, _ := l.memory("main")
	other, _ := l.memory("instance1")
	t.Logf("LOW main has %d MB and instance1 %d MB", has>>20, other>>20)
	if has < given+gigabyte/2 {
		t.Errorf("main has %d MB and was given %d MB: want the memory that instance1 did not use", has>>20, given>>20)
	}
	if has+other > 6*gigabyte+64<<20 {
		t.Errorf("main and instance1 have %d MB together, want the limit of 6 GB at most", (has+other)>>20)
	}
	if out, _ := l.run(t, "-C", l.repo, "logs", "main"); !strings.Contains(out, "organization1.project1.main was low") {
		t.Errorf("the log of main says that it was low:\n%s", lastLines(out, 8))
	}
}

// TestMemoryOutKillsAndAnswers fills an instance that has all its recommended memory, and its
// swap. Its kernel then kills the program that grows, the largest one; the other programs go on,
// and the instance answers all the time.
func TestMemoryOutKillsAndAnswers(t *testing.T) {
	l := &lowMemory{balanceEnv: newBalance(t)}
	addLayer(t, l.repo, "memory", "resources:\n  memory: 4GB\n  memory_min: 1GB\n")
	l.started("main")
	if given := l.settled("main"); given != 4*gigabyte {
		t.Fatalf("alone, main is given %d MB, want its 4 GB", given>>20)
	}
	full := l.load()
	// More than the instance's memory and its swap of 3 GB together.
	l.grow(9000, "")
	killed := false
	for start := time.Now(); !killed && time.Since(start) < 6*time.Minute; time.Sleep(2 * time.Second) {
		killed = l.kills() > 0
	}
	if !killed {
		t.Errorf("main's kernel killed nothing within 6 minutes")
	}
	l.answered(full)
	programs := "pgrep -f '^python3 /tmp/grow.py' | wc -l; pgrep -f '^python3 /tmp/keep.py' | wc -l; " +
		"cat /tmp/grow.log 2>/dev/null"
	if out, _ := l.ask(programs, time.Minute); out != "0\n4" {
		t.Errorf("the program that grew is gone and the four others run: got %q, want 0 and 4", out)
	}
}
