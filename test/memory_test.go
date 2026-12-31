// System tests of an instance's memory.
//
// These tests need KVM and run on the test machine. TestMemoryFootprint measures the proportional
// resident memory (PSS) of the instance's processes on the host (Caspian's host process, Cloud
// Hypervisor and, with shared folders, virtiofsd), at rest and after the guest used memory.
// TestMemoryOfARunningInstance takes memory from a running instance and gives it back.
package test

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"caspian/internal/vm/cloudhypervisor"
)

// footprint returns the PSS and RSS, in MB, of each process whose command
// line names the instance's run folder, and their total PSS.
func footprint(t *testing.T, runDir string) (string, int) {
	t.Helper()
	cmdlines, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	var lines []string
	total := 0
	for _, path := range cmdlines {
		cmdline, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(cmdline), runDir) {
			continue
		}
		f, err := os.Open(filepath.Join(filepath.Dir(path), "smaps_rollup"))
		if err != nil {
			continue
		}
		values := map[string]int{}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(fields) == 3 && fields[2] == "kB" {
				values[strings.TrimSuffix(fields[0], ":")], _ = strconv.Atoi(fields[1])
			}
		}
		_ = f.Close()
		name := filepath.Base(strings.SplitN(string(cmdline), "\x00", 2)[0])
		lines = append(lines, fmt.Sprintf("%s PSS %d MB (RSS %d MB)", name, values["Pss"]>>10, values["Rss"]>>10))
		total += values["Pss"] >> 10
	}
	return strings.Join(lines, ", "), total
}

func TestMemoryFootprint(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	measure := func(instance, moment string, wait time.Duration) {
		time.Sleep(wait) // the guest reports freed pages to the host every few seconds
		detail, total := footprint(t, filepath.Join(e.runDir, "caspian", "organization1", "project1", instance))
		t.Logf("MEMORY %s, %s: %d MB in all: %s", instance, moment, total, detail)
	}
	workload := func(instance string) {
		t.Logf("in the guest: %s", e.inVM(t, instance, "free -m | sed -n 2p"))
		measure(instance, "at rest after boot", 20*time.Second)
		e.inVM(t, instance, `python3 -c "b = bytearray(b'x') * (1 << 30)"`)
		measure(instance, "after a program used 1 GB and exited", 15*time.Second)
		e.inVM(t, instance, "head -c 1G /dev/urandom > /work/big")
		t.Logf("in the guest: %s", e.inVM(t, instance, "free -m | sed -n 2p"))
		measure(instance, "with 1 GB in the page cache", 5*time.Second)
		e.inVM(t, instance, "rm /work/big && sudo sh -c 'sync; echo 3 > /proc/sys/vm/drop_caches'")
		measure(instance, "after dropping the page cache", 15*time.Second)
	}

	if _, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatal("create main")
	}
	workload("main")
	if _, ok := e.run(t, "-C", repo, "stop", "main"); !ok {
		t.Fatal("stop main")
	}

	// With a shared folder, guest memory is shared with virtiofsd.
	declareInstance(t, repo, "instance1", "mounts:\n  folders: [$cache/memory:/cache/shared]\n")
	if _, ok := e.created(t, "-C", repo, "create", "instance1", "--create-mount-folders"); !ok {
		t.Fatal("create instance1")
	}
	workload("instance1")
}

// Caspian takes 1 GB from a running instance and gives it back: the host and the guest agree on
// what the instance has, and the balloon is not counted as memory that the instance uses.
func TestMemoryOfARunningInstance(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	addLayer(t, repo, "memory", "resources:\n  memory: 4GB\n  memory_min: 1GB\n")
	if out, ok := e.run(t, "-C", repo, "config", "check"); !ok {
		t.Fatalf("config check with memory_min: %s", out)
	}
	if out, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatalf("create main: %s", out)
	}
	const gb = int64(1) << 30
	sandbox := (&cloudhypervisor.Backend{}).Attach(filepath.Join(e.runDir, "caspian", "organization1", "project1", "main"))
	// has waits until the instance has a size, or 30 s, and returns what it has and was given.
	has := func(want int64) (int64, int64) {
		t.Helper()
		var has, given int64
		for start := time.Now(); time.Since(start) < 30*time.Second; time.Sleep(200 * time.Millisecond) {
			var err error
			if has, given, err = sandbox.Memory(); err != nil {
				t.Fatalf("the instance's memory: %v", err)
			}
			if has == want {
				break
			}
		}
		return has, given
	}
	// usage returns what the card of the instance shows as the memory it occupies and has, in MB.
	usage := func() (float64, float64) {
		t.Helper()
		out, _ := e.run(t, "-C", repo, "status", "main")
		m := regexp.MustCompile(`([0-9.]+) (MB|GB) occupied of ([0-9.]+) (MB|GB)`).FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("status shows no memory: %s", out)
		}
		mb := func(number, unit string) float64 {
			n, _ := strconv.ParseFloat(number, 64)
			if unit == "GB" {
				n *= 1024
			}
			return n
		}
		return mb(m[1], m[2]), mb(m[3], m[4])
	}
	// balloon returns what the balloon holds in the guest, in pages of 4 kB. The guest's counter
	// is not exact at every moment: one run of many read a single page above 1 GB, so the checks
	// below accept a difference under 1 MB.
	balloon := func() int64 {
		t.Helper()
		out := e.inVM(t, "main", "grep nr_balloon_pages /proc/vmstat")
		pages, err := strconv.ParseInt(strings.TrimPrefix(out, "nr_balloon_pages "), 10, 64)
		if err != nil {
			t.Fatalf("the guest's balloon: %q", out)
		}
		return pages
	}
	const megabyteOfPages = 256

	if has, given := has(4 * gb); has != 4*gb || given != 4*gb {
		t.Errorf("after the boot the instance has %d and was given %d, want 4 GB for both", has, given)
	}
	usedBefore, totalBefore := usage()

	if err := sandbox.GiveMemory(3 * gb); err != nil {
		t.Fatalf("give the instance 3 GB: %v", err)
	}
	if has, given := has(3 * gb); has != 3*gb || given != 3*gb {
		t.Errorf("with 3 GB given, the instance has %d and was given %d", has, given)
	}
	if got := balloon(); got < 262144-megabyteOfPages || got > 262144+megabyteOfPages {
		t.Errorf("in the guest, the balloon holds %d pages, want 1 GB: 262144 pages", got)
	}
	used, total := usage()
	t.Logf("MEMORY status before: %.0f MB of %.0f MB; with 1 GB taken: %.0f MB of %.0f MB", usedBefore, totalBefore,
		used, total)
	if total < totalBefore-1100 || total > totalBefore-900 {
		t.Errorf("status shows that the instance has %.0f MB, want 1 GB less than %.0f MB", total, totalBefore)
	}
	if used > usedBefore+300 {
		t.Errorf("status counts the balloon as occupied memory: %.0f MB, and %.0f MB before", used, usedBefore)
	}
	if out := e.inVM(t, "main", "caspian-guest motd"); !strings.Contains(out, " GB of 4 GB RAM") {
		t.Errorf("the welcome does not show what the instance has now: %s", out)
	}

	if err := sandbox.GiveMemory(4 * gb); err != nil {
		t.Fatalf("give the instance its 4 GB back: %v", err)
	}
	if has, given := has(4 * gb); has != 4*gb || given != 4*gb {
		t.Errorf("with its memory back, the instance has %d and was given %d", has, given)
	}
	if got := balloon(); got > megabyteOfPages {
		t.Errorf("in the guest, the balloon holds %d pages after it gave the memory back", got)
	}
	if out := e.inVM(t, "main", `python3 -c "b = bytearray(b'x') * (3 << 30); print('took 3 GB')"`); out != "took 3 GB" {
		t.Errorf("a program that takes 3 GB of the 4 GB: %s", out)
	}
}
