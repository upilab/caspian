//go:build linux

// What `caspian status` shows of the guest.
//
// Both are read from /proc rather than from the image's tools, which an image may lack: the
// processes without the kernel's threads, with their users and command lines, and the guest's
// load, memory and disks.
//
// Key responsibilities:
//
//   - Processes: for `caspian status <name>`, each process's ID, user name, resident memory, CPU time,
//     start time and command line; kernel threads, which have no command line, are left out.
//   - Statistics: for `caspian status` and the memory balance, the load averages, the memory in
//     use and in total, what the balloon holds, and the used and total space of / and /work.

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"caspian/internal/protocol"
)

// clockTicks is the kernel's USER_HZ, the unit of /proc's CPU times.
const clockTicks = 100

// processes lists the guest's processes, without the kernel's threads.
func processes() []protocol.Process {
	users := userNames()
	dirs, _ := filepath.Glob("/proc/[0-9]*")
	var list []protocol.Process
	for _, dir := range dirs {
		pid, err := strconv.Atoi(filepath.Base(dir))
		if err != nil {
			continue
		}
		command := commandLine(dir)
		fields := statFields(dir)
		if command == "" || len(fields) < 22 {
			continue // a kernel thread, or a process that just ended
		}
		utime, _ := strconv.ParseInt(fields[11], 10, 64)
		stime, _ := strconv.ParseInt(fields[12], 10, 64)
		start, _ := strconv.ParseInt(fields[19], 10, 64)
		rss, _ := strconv.ParseInt(fields[21], 10, 64)
		list = append(list, protocol.Process{
			PID: pid, User: users[processUID(dir)], RSS: rss * int64(os.Getpagesize()),
			CPU: (utime + stime) * 1000 / clockTicks, Started: start * 1000 / clockTicks, Command: command,
		})
	}
	return list
}

// commandLine returns a process's arguments separated by spaces.
func commandLine(dir string) string {
	data, _ := os.ReadFile(filepath.Join(dir, "cmdline"))
	return strings.TrimSpace(strings.ReplaceAll(string(data), "\x00", " "))
}

// statFields returns the fields of /proc/<pid>/stat after the command's
// name, which may hold spaces: field 3 of proc(5) is the first.
func statFields(dir string) []string {
	data, _ := os.ReadFile(filepath.Join(dir, "stat"))
	text := string(data)
	end := strings.LastIndexByte(text, ')')
	if end < 0 {
		return nil
	}
	return strings.Fields(text[end+1:])
}

// processUID returns the real user ID of a process.
func processUID(dir string) string {
	data, _ := os.ReadFile(filepath.Join(dir, "status"))
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "Uid:"); ok {
			if fields := strings.Fields(rest); len(fields) > 0 {
				return fields[0]
			}
		}
	}
	return ""
}

// userNames maps user IDs to names from /etc/passwd.
func userNames() map[string]string {
	names := map[string]string{}
	data, _ := os.ReadFile("/etc/passwd")
	for _, line := range strings.Split(string(data), "\n") {
		if fields := strings.Split(line, ":"); len(fields) > 2 {
			names[fields[2]] = fields[0]
		}
	}
	return names
}

// balloonPages returns the number of pages that the balloon holds, from a vmstat file, or 0.
func balloonPages(path string) int64 {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "nr_balloon_pages "); ok {
			pages, _ := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
			return max(pages, 0)
		}
	}
	return 0
}

// loadAverages returns the averages of the last 1, 5 and 15 minutes from a loadavg file, or
// zeros.
func loadAverages(path string) [3]float64 {
	var load [3]float64
	data, err := os.ReadFile(path)
	if err != nil {
		return load
	}
	fields := strings.Fields(string(data))
	for i := 0; i < len(load) && i < len(fields); i++ {
		if n, err := strconv.ParseFloat(fields[i], 64); err == nil && n >= 0 {
			load[i] = n
		}
	}
	return load
}

// stats samples the guest's load, memory and disks.
func stats() protocol.GuestStats {
	load := loadAverages("/proc/loadavg")
	s := protocol.GuestStats{Disks: map[string][2]int64{}, Load: load}
	memory := map[string]int64{}
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				n, _ := strconv.ParseInt(fields[1], 10, 64)
				memory[strings.TrimSuffix(fields[0], ":")] = n << 10
			}
		}
	}
	// The balloon's pages count as used in the guest's own numbers, since the balloon gives
	// memory back when the guest runs out of it. They are not what the guest occupies.
	s.MemoryBalloon = balloonPages("/proc/vmstat") * int64(os.Getpagesize())
	s.MemoryTotal = memory["MemTotal"]
	s.MemoryUsed = max(memory["MemTotal"]-memory["MemAvailable"]-s.MemoryBalloon, 0)
	s.MemorySwap = max(memory["SwapTotal"]-memory["SwapFree"], 0)
	for _, mount := range []string{"/", "/work"} {
		var fs unix.Statfs_t
		if unix.Statfs(mount, &fs) == nil {
			total := int64(fs.Blocks) * fs.Bsize
			s.Disks[mount] = [2]int64{total - int64(fs.Bfree)*fs.Bsize, total}
		}
	}
	return s
}
