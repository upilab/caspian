//go:build linux

// System test of an instance's disks.
//
// These tests need KVM and run on the test machine.
//
// Key responsibilities:
//
//   - Sizes: from resources.disk and system_disk, as df sees them in the instance.
//   - Changes: a raised setting grows the disks at the next start, and a lower one only warns.
//   - Trimming: the space deleted files free goes back to the host at start.
package test

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// setDisks writes the disk sizes into the project's resources, in a layer
// after caspian.yaml.
func setDisks(t *testing.T, repo, disk, system string) {
	t.Helper()
	addLayer(t, repo, "disks", "resources:\n  disk: "+disk+"\n  system_disk: "+system+"\n")
}

// fsSizes returns the sizes in GB of the file systems of /work and /, as df
// sees them in the instance.
func (e env) fsSizes(t *testing.T) (work, system float64) {
	t.Helper()
	fields := strings.Fields(e.inVM(t, "main", "df -B1M --output=size /work / | tail -n 2"))
	if len(fields) != 2 {
		t.Fatalf("df: %v", fields)
	}
	work, _ = strconv.ParseFloat(fields[0], 64)
	system, _ = strconv.ParseFloat(fields[1], 64)
	return work / 1024, system / 1024
}

// usedOnHost returns the space work.img takes on the host, in MB.
func (e env) usedOnHost(t *testing.T) int {
	t.Helper()
	out, err := exec.Command("du", "-m", filepath.Join(e.home, "state", "caspian", "organization1", "project1", "main",
		"work.img")).Output()
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(strings.Fields(string(out))[0])
	return n
}

func TestDisks(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	setDisks(t, repo, "10GB", "5GB")
	if out, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatalf("create main:\n%s", out)
	}
	defer e.stopAll()
	// ext4 keeps a little of each disk for itself.
	if work, system := e.fsSizes(t); work < 9.5 || work > 10 || system < 4.5 || system > 5 {
		t.Errorf("/work is %.1f GB and / %.1f GB, want about 10 and 5", work, system)
	}

	// A deleted file's space goes back to the host at the next start.
	e.inVM(t, "main", "dd if=/dev/urandom of=/work/big bs=1M count=1024 status=none && rm /work/big && sync")
	if used := e.usedOnHost(t); used < 1000 {
		t.Fatalf("work.img takes %d MB after writing 1 GB; the test cannot tell trimming apart", used)
	}
	if out, ok := e.timed(t, "-C", repo, "restart", "main"); !ok {
		t.Fatalf("restart main:\n%s", out)
	}
	deadline := time.Now().Add(30 * time.Second)
	for e.usedOnHost(t) > 500 && time.Now().Before(deadline) {
		time.Sleep(time.Second)
	}
	if used := e.usedOnHost(t); used > 500 {
		t.Errorf("work.img still takes %d MB after the start trimmed it", used)
	}

	// Raised settings grow both disks at the next start, files kept.
	e.inVM(t, "main", "echo kept > /work/file")
	setDisks(t, repo, "30GB", "8GB")
	out, ok := e.timed(t, "-C", repo, "restart", "main")
	if !ok || strings.Count(out, "Grew") != 2 || !strings.Contains(out, "10 GB to 30 GB") ||
		!strings.Contains(out, "5 GB to 8 GB") {
		t.Errorf("restart grows both disks:\n%s", out)
	}
	if work, system := e.fsSizes(t); work < 29 || work > 30 || system < 7.5 || system > 8 {
		t.Errorf("/work is %.1f GB and / %.1f GB after growing, want about 30 and 8", work, system)
	}
	if got := e.inVM(t, "main", "cat /work/file"); got != "kept" {
		t.Errorf("/work/file after growing: %q", got)
	}

	// A lower setting only warns: a disk never shrinks.
	setDisks(t, repo, "20GB", "8GB")
	out, ok = e.timed(t, "-C", repo, "restart", "main")
	if !ok || !strings.Contains(out, "is 30 GB, more than resources.disk (20 GB)") ||
		!strings.Contains(out, "never makes a disk smaller") {
		t.Errorf("restart warns about the smaller setting:\n%s", out)
	}
	if work, _ := e.fsSizes(t); work < 29 {
		t.Errorf("/work is %.1f GB after a lower setting, want it kept at about 30", work)
	}
}
