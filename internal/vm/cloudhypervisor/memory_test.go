package cloudhypervisor

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"caspian/internal/vm"
)

// fakeAPI serves Cloud Hypervisor's API for a sandbox of 4 GB on a run folder's socket: vm.info
// answers with the balloon that vm.resize last asked for, and has is what the guest's balloon
// left the sandbox. It returns the run folder and the balloon's size.
func fakeAPI(t *testing.T, has int64) (string, *int64) {
	t.Helper()
	runDir := t.TempDir()
	listener, err := net.Listen("unix", filepath.Join(runDir, "api.sock"))
	if err != nil {
		t.Fatal(err)
	}
	balloon := new(int64)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/vm.info", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"config":{"memory":{"size":%d},"balloon":{"size":%d}},"state":"Running",`+
			`"memory_actual_size":%d,"device_tree":{}}`, int64(4<<30), *balloon, has)
	})
	mux.HandleFunc("PUT /api/v1/vm.resize", func(w http.ResponseWriter, r *http.Request) {
		var resize struct {
			Balloon int64 `json:"desired_balloon"`
		}
		body, _ := io.ReadAll(r.Body)
		if json.Unmarshal(body, &resize) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		*balloon = resize.Balloon
		w.WriteHeader(http.StatusNoContent)
	})
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return runDir, balloon
}

func TestMemoryOfARunningSandbox(t *testing.T) {
	runDir, balloon := fakeAPI(t, 3<<30)
	sandbox := (&Backend{}).Attach(runDir)
	for give, want := range map[int64]int64{
		1 << 30:           3 << 30,
		1<<30 + 1:         3<<30 - 1<<20, // the balloon is in whole MB, and never takes what was given
		4 << 30:           0,
		8 << 30:           0,
		3<<30 + 512<<20:   512 << 20,
		int64(1536) << 20: int64(2560) << 20,
	} {
		if err := sandbox.GiveMemory(give); err != nil {
			t.Fatalf("GiveMemory(%d): %v", give, err)
		}
		if *balloon != want {
			t.Errorf("GiveMemory(%d) asked the balloon for %d, want %d", give, *balloon, want)
		}
	}
	if err := sandbox.GiveMemory(1 << 30); err != nil {
		t.Fatal(err)
	}
	has, given, err := sandbox.Memory()
	if err != nil || has != 3<<30 || given != 1<<30 {
		t.Errorf("Memory() = %d, %d, %v; want what it has, %d, and what it was given, %d", has, given, err,
			int64(3<<30), int64(1<<30))
	}
	// More requests than the API accepts connections at once: each closes its own.
	for i := 0; i < 30; i++ {
		if _, _, err := sandbox.Memory(); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
}

// An answer without the sandbox's memory is an error, not a sandbox with no memory.
func TestMemoryAnswersThatDoNotTellIt(t *testing.T) {
	for _, answer := range []string{
		`{}`, `not json`, `{"config":{"memory":{"size":4294967296}},"memory_actual_size":4294967296}`,
		`{"config":{"memory":{"size":4294967296},"balloon":{"size":0}},"memory_actual_size":0}`,
		`{"config":{"memory":{"size":4294967296},"balloon":{"size":8589934592}},"memory_actual_size":1}`,
		`{"config":{"memory":{"size":4294967296},"balloon":{"size":0}},"memory_actual_size":8589934592}`,
	} {
		runDir := t.TempDir()
		listener, err := net.Listen("unix", filepath.Join(runDir, "api.sock"))
		if err != nil {
			t.Fatal(err)
		}
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, answer)
		})}
		go func() { _ = server.Serve(listener) }()
		sandbox := (&Backend{}).Attach(runDir)
		if _, _, err := sandbox.Memory(); err == nil {
			t.Errorf("Memory() with the answer %s: no error", answer)
		}
		if err := sandbox.GiveMemory(1 << 30); err == nil {
			t.Errorf("GiveMemory with the answer %s: no error", answer)
		}
		_ = server.Close()
	}
	if _, _, err := (&Backend{}).Attach(t.TempDir()).Memory(); err == nil {
		t.Error("Memory() of a run folder without an API socket: no error")
	}
}

func TestBalloonAtTheStart(t *testing.T) {
	cases := []struct {
		memory, atBoot int64
		want           string
	}{
		{4 << 30, 0, "size=0,"},
		{4 << 30, 4 << 30, "size=0,"},
		{4 << 30, 8 << 30, "size=0,"},
		{4 << 30, 1 << 30, "size=3221225472,"},
		{4 << 30, 1<<30 + 1, "size=3220176896,"}, // whole MB, and never what was given
		{24 << 30, 2 << 30, "size=23622320128,"},
	}
	for _, c := range cases {
		spec := vm.Spec{Memory: c.memory, MemoryAtBoot: c.atBoot, RunDir: "/run/x"}
		args := (&Backend{}).arguments(spec, "/run/x/vsock.sock")
		i := slices.Index(args, "--balloon")
		if i < 0 || !strings.HasPrefix(args[i+1], c.want) ||
			!strings.HasSuffix(args[i+1], ",deflate_on_oom=on,free_page_reporting=on") {
			t.Errorf("memory %d, at boot %d: %v, want --balloon %s…", c.memory, c.atBoot, args, c.want)
		}
		if j := slices.Index(args, "--api-socket"); j < 0 || args[j+1] != "path=/run/x/api.sock" {
			t.Errorf("--api-socket is missing or wrong in %v", args)
		}
	}
}
