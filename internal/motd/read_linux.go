//go:build linux

// Reading the VM for the welcome.
//
// Key responsibilities:
//
//   - Machine: the CPUs, the memory from /proc/meminfo, the free space in /work and the uptime
//     from /proc/uptime. A value that cannot be read is zero, since a login never fails for the
//     welcome.
//   - Instance: its full name, from the first line of the configuration file, or the host name.
//   - Show: the welcome with the notices, on a terminal's colors ([Show]).

package motd

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"caspian/internal/notices"
	"caspian/internal/tools"
	"caspian/internal/ui"
)

// instancePrefix starts the configuration file's first line, which names the
// instance (see internal/instructions).
const instancePrefix = "# The configuration of "

// Show writes the welcome to out, with colors when out is a terminal: the
// machine, and notices such as boot notices and missing configured tools.
func Show(out io.Writer, version string) error {
	w := Read(version, tools.ConfigFile)
	w.Notices = append(w.Notices, readNotices(notices.File)...)
	configured, err := tools.Here()
	if err != nil {
		w.Notices = append(w.Notices, Notice{Text: "the configuration cannot be read: " + err.Error()})
	}
	home, _ := os.UserHomeDir()
	runner := tools.Runner{Home: home, Version: version, Env: os.Environ()}
	w.Notices = append(w.Notices, MissingTools(runner.Missing(configured))...)
	_, err = fmt.Fprint(out, w.Text(ui.New(out)))
	return err
}

// readNotices turns the ephemeral JSON notices written by caspian-init into
// cleaned welcome notices.
func readNotices(path string) []Notice {
	items := (notices.Store{Path: path}).Read()
	out := make([]Notice, 0, len(items))
	for _, item := range items {
		if text := strings.TrimSpace(ui.Clean(item.Message)); text != "" {
			out = append(out, Notice{Text: text})
		}
	}
	return out
}

// Read returns the welcome's machine and instance, with no notices.
func Read(version, configFile string) Welcome {
	w := Welcome{Instance: instance(configFile), Version: version, CPUs: runtime.NumCPU()}
	w.Memory, w.MemoryOf = memory("/proc/meminfo", "/proc/vmstat")
	var fs unix.Statfs_t
	if unix.Statfs("/work", &fs) == nil {
		w.WorkFree = fs.Bavail * uint64(fs.Bsize)
	}
	if data, err := os.ReadFile("/proc/uptime"); err == nil {
		if fields := strings.Fields(string(data)); len(fields) > 0 {
			if seconds, err := strconv.ParseFloat(fields[0], 64); err == nil {
				w.Uptime = time.Duration(seconds * float64(time.Second))
			}
		}
	}
	return w
}

// instance returns the instance's full name from the configuration file's
// first line, or the host name when there is none.
func instance(configFile string) string {
	if f, err := os.Open(configFile); err == nil {
		defer func() { _ = f.Close() }()
		line, _ := bufio.NewReader(f).ReadString('\n')
		if rest, ok := strings.CutPrefix(line, instancePrefix); ok {
			if name, _, ok := strings.Cut(rest, ","); ok && name != "" {
				return ui.Clean(name)
			}
		}
	}
	name, _ := os.Hostname()
	return name
}

// memory returns the memory the VM has now, and its whole memory when the balloon holds a part of
// it (zero otherwise), in bytes. The balloon's pages are in the vmstat file: the kernel counts
// them in MemTotal, as used memory.
func memory(meminfo, vmstat string) (has, of uint64) {
	total := memTotal(meminfo)
	data, err := os.ReadFile(vmstat)
	if err != nil {
		return total, 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "nr_balloon_pages "); ok {
			pages, _ := strconv.ParseUint(strings.TrimSpace(rest), 10, 64)
			if balloon := pages * uint64(os.Getpagesize()); balloon > 0 && balloon < total {
				return total - balloon, total
			}
		}
	}
	return total, 0
}

// memTotal returns MemTotal from a meminfo file, in bytes, or 0.
func memTotal(path string) uint64 {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "MemTotal:"); ok {
			if kb, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64); err == nil {
				return kb * 1024
			}
		}
	}
	return 0
}
