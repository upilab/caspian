//go:build linux

// System test of what `caspian status` shows of the running instances.
//
// This test needs KVM and runs on the test machine. It checks the load and the occupied memory
// that `status` shows, with an instance whose CPUs are busy, and that a guest which does not
// answer costs `status` a short wait and takes nothing from the lines of the other instances.
package test

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// hypervisor sends a call without a body to the API of an instance's hypervisor, such as
// vm.pause.
func (e env) hypervisor(t *testing.T, name, call string) {
	t.Helper()
	socket := filepath.Join(e.runDir, "caspian", "organization1", "project1", name, "api.sock")
	client := http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}}}
	request, err := http.NewRequest(http.MethodPut, "http://localhost/api/v1/"+call, nil)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s of %s: %v", call, name, err)
	}
	_ = answer.Body.Close()
	if answer.StatusCode/100 != 2 {
		t.Fatalf("%s of %s: %s", call, name, answer.Status)
	}
}

// usage returns the load and the occupied memory in an instance's line of `caspian status`, as
// a pipe gets it: "-" for both while its guest has not answered. It also returns how long the
// command took.
func (e env) usage(t *testing.T, repo, name string) (load, occupied string, took time.Duration) {
	t.Helper()
	start := time.Now()
	out, _ := e.run(t, "-C", repo, "status")
	took = time.Since(start)
	line := regexp.MustCompile(`(?m)^organization1\.project1\.` + name +
		`\s.*\s(?:yes|no)\s+\S+\s+(\d+%|-)\s+(-|[\d.]+ (?:MB|GB))`).FindStringSubmatch(out)
	if line == nil {
		t.Fatalf("status has no load and occupied memory for %s:\n%s", name, out)
	}
	return line[1], line[2], took
}

func TestStatusShowsWhatInstancesUse(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	declareInstance(t, repo, "instance1", "")
	for _, name := range []string{"main", "instance1"} {
		if out, ok := e.created(t, "-C", repo, "create", name); !ok {
			t.Fatalf("create %s: %s", name, out)
		}
	}
	percent := func(load string) int {
		n, err := strconv.Atoi(strings.TrimSuffix(load, "%"))
		if err != nil {
			t.Fatalf("a load of %q is no percentage", load)
		}
		return n
	}

	// Both guests answer: each line has its load and what the instance occupies.
	for _, name := range []string{"main", "instance1"} {
		if load, occupied, _ := e.usage(t, repo, name); load == "-" || occupied == "-" {
			t.Errorf("%s shows a load of %s and %s occupied, want both", name, load, occupied)
		}
	}

	// main's CPUs are all busy for 20 s. The load is the average of the last minute, so it has
	// then reached about a quarter of the CPUs; the guest answers in time while it is busy.
	e.inVM(t, "main", "for i in $(seq $(nproc)); do timeout 20 yes > /dev/null & done; wait")
	busy, _, _ := e.usage(t, repo, "main")
	idle, _, quick := e.usage(t, repo, "instance1")
	t.Logf("STATUS load of the busy instance %s, of the idle one %s; status took %.2f s", busy, idle,
		quick.Seconds())
	if percent(busy) < 15 || percent(busy) > 100 {
		t.Errorf("after 20 s with every CPU busy, main shows a load of %s, want 15%% to 100%%", busy)
	}
	if percent(idle) >= percent(busy) {
		t.Errorf("the idle instance shows a load of %s, and the busy one %s", idle, busy)
	}

	// A guest that does not answer: its hypervisor holds the VM. Status waits for it once, half
	// a second, shows it without its guest's numbers, and the other instance with them.
	e.hypervisor(t, "instance1", "vm.pause")
	load, occupied, slow := e.usage(t, repo, "instance1")
	t.Logf("STATUS beside a guest that does not answer, status took %.2f s", slow.Seconds())
	if load != "-" || occupied != "-" {
		t.Errorf("a guest that does not answer shows a load of %s and %s occupied, want none", load, occupied)
	}
	if slow > quick+time.Second {
		t.Errorf("beside a guest that does not answer, status took %.2f s, and %.2f s before: want at most 1 s "+
			"more", slow.Seconds(), quick.Seconds())
	}
	if load, occupied, _ := e.usage(t, repo, "main"); load == "-" || occupied == "-" {
		t.Errorf("beside a guest that does not answer, main shows a load of %s and %s occupied", load, occupied)
	}
	if state, _, _ := e.instanceLine(t, "instance1"); state != "running" {
		t.Errorf("the instance whose guest does not answer is %s, want running", state)
	}

	// The guest answers again.
	e.hypervisor(t, "instance1", "vm.resume")
	for start := time.Now(); ; time.Sleep(200 * time.Millisecond) {
		if load, occupied, _ = e.usage(t, repo, "instance1"); load != "-" || time.Since(start) > 10*time.Second {
			break
		}
	}
	if load == "-" || occupied == "-" {
		t.Errorf("after its VM runs again, instance1 shows a load of %s and %s occupied", load, occupied)
	}
}
