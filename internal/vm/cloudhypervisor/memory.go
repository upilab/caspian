// The memory of a running sandbox: its balloon, through Cloud Hypervisor's API socket.
//
// A sandbox boots with its recommended memory as its size, and its balloon holds the part it is
// not given. Cloud Hypervisor's API, HTTP on a Unix socket in the run folder, tells what the
// sandbox has and changes the balloon while it runs. The run folder belongs to the developer, and
// the guest cannot reach the socket.
//
// Key responsibilities:
//
//   - At the start: [balloonAtBoot], the balloon of a sandbox that boots below its recommended
//     memory.
//   - While it runs: [api.memory] reads what the sandbox has and what it was given, and
//     [api.giveMemory] sets what it is given.

package cloudhypervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"caspian/internal/vm"
)

// megabyte is the unit of a balloon's size.
const megabyte = 1 << 20

// apiTimeout bounds one request to Cloud Hypervisor's API, which answers in milliseconds: the
// guest's balloon follows a new size afterwards, on its own.
const apiTimeout = 5 * time.Second

// maxAPIAnswer bounds an answer of the API; vm.info is a few kB.
const maxAPIAnswer = 1 << 20

// api is Cloud Hypervisor's API socket of one sandbox.
type api struct{ socket string }

// apiOf returns the API socket of the sandbox in a run folder. Its path is shorter than those of
// the vsock sockets beside it, so it fits a Unix socket's path whenever they do.
func apiOf(runDir string) api {
	return api{socket: filepath.Join(runDir, "api.sock")}
}

// balloonAtBoot returns the size of the balloon a sandbox starts with, in bytes: the part of its
// memory that it is not given at boot, in whole MB.
func balloonAtBoot(spec vm.Spec) int64 {
	if spec.MemoryAtBoot <= 0 || spec.MemoryAtBoot >= spec.Memory {
		return 0
	}
	return (spec.Memory - spec.MemoryAtBoot) / megabyte * megabyte
}

// info is the part of vm.info's answer that tells a sandbox's memory.
type info struct {
	Config struct {
		Memory struct {
			Size int64 `json:"size"`
		} `json:"memory"`
		Balloon *struct {
			Size int64 `json:"size"`
		} `json:"balloon"`
	} `json:"config"`
	// MemoryActualSize is the size minus what the guest's balloon holds now.
	MemoryActualSize int64 `json:"memory_actual_size"`
}

// memory returns the memory the sandbox has now and the memory it was given, in bytes.
func (a api) memory() (has, given int64, err error) {
	i, err := a.info()
	if err != nil {
		return 0, 0, err
	}
	return i.MemoryActualSize, i.Config.Memory.Size - i.Config.Balloon.Size, nil
}

// giveMemory gives the sandbox this much of its memory, in bytes: the balloon is asked for the
// rest, in whole MB. More than the sandbox's size gives it all.
func (a api) giveMemory(bytes int64) error {
	i, err := a.info()
	if err != nil {
		return err
	}
	balloon := max(i.Config.Memory.Size-bytes, 0) / megabyte * megabyte
	body, err := json.Marshal(map[string]int64{"desired_balloon": balloon})
	if err != nil {
		return err
	}
	_, err = a.request(http.MethodPut, "vm.resize", body)
	return err
}

// info asks Cloud Hypervisor for the sandbox's memory, and checks that the answer has it.
func (a api) info() (info, error) {
	var i info
	answer, err := a.request(http.MethodGet, "vm.info", nil)
	if err != nil {
		return i, err
	}
	if err := json.Unmarshal(answer, &i); err != nil {
		return i, fmt.Errorf("cloud-hypervisor's vm.info: %w", err)
	}
	size := i.Config.Memory.Size
	if size <= 0 || i.Config.Balloon == nil || i.Config.Balloon.Size < 0 || i.Config.Balloon.Size > size ||
		i.MemoryActualSize <= 0 || i.MemoryActualSize > size {
		return i, fmt.Errorf("cloud-hypervisor's vm.info does not tell the sandbox's memory")
	}
	return i, nil
}

// request sends one request to the API and returns the answer's body. Each request has a
// connection of its own, closed after it: the API accepts only about ten connections at once.
func (a api) request(method, command string, body []byte) ([]byte, error) {
	client := http.Client{Timeout: apiTimeout, Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", a.socket)
		},
	}}
	request, err := http.NewRequest(method, "http://localhost/api/v1/"+command, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("cloud-hypervisor's %s: %w", command, err)
	}
	defer func() { _ = response.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(response.Body, maxAPIAnswer))
	if err != nil {
		return nil, fmt.Errorf("cloud-hypervisor's %s: %w", command, err)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return nil, fmt.Errorf("cloud-hypervisor's %s: %s", command, response.Status)
	}
	return answer, nil
}
