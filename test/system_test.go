//go:build linux

// System test of what the guest sets up at boot.
//
// These tests need KVM and run on the test machine. They check, in an instance, what systemd,
// udev and a container runtime set up elsewhere: /dev/shm and /dev/mqueue, cgroup v2, /run with
// /run/lock and dev's runtime folder, FUSE and TUN, the open-file limits, the image's sysctl
// settings and /etc/hostname.
package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// standardSystem prints one line per part of the standard system, for
// TestStandardSystem to compare.
const standardSystem = `
echo "shm=$(stat -c %a /dev/shm)"
echo "lock=$(python3 -c 'import multiprocessing; multiprocessing.Lock(); print("ok")' 2>&1 | tail -1)"
echo "mqueue=$(awk '$2=="/dev/mqueue" {print $3}' /proc/mounts)"
echo "cgroup=$(awk '$2=="/sys/fs/cgroup" {print $3}' /proc/mounts)"
echo "run=$(stat -c %a /run) var_lock=$(stat -L -c %a /var/lock)"
echo "runtime=$(stat -c '%a %U' "$XDG_RUNTIME_DIR") $([ "$XDG_RUNTIME_DIR" = "/run/user/$(id -u)" ] && echo ok)"
echo "devices=$(stat -c %a /dev/fuse /dev/net/tun | tr '\n' ' ')"
echo "files=$(ulimit -Sn) $(ulimit -Hn)"
echo "map_count=$(sysctl -n vm.max_map_count)"
echo "hostname=$([ "$(cat /etc/hostname)" = "$(hostname)" ] && echo ok)"
`

// wantSystem is what standardSystem prints in an instance.
const wantSystem = `shm=1777
lock=ok
mqueue=mqueue
cgroup=cgroup2
run=755 var_lock=1777
runtime=700 dev ok
devices=666 666 
files=4096 524288
map_count=1048576
hostname=ok`

// gitUserName prints the name that Git's configuration gives an author in a
// new repository, or none.
const gitUserName = `cd "$(mktemp -d)" && git init -q . && git config user.name || echo none`

func TestStandardSystem(t *testing.T) {
	e := setup(t)
	repo := copyProject(t, e)
	// This project has no Git service, so the developer's name and email do
	// not reach Git in its VM.
	writeHostFile(t, e.home, "8GB", "user:\n  name: Jane Doe\n  email: jane@organization1.example\n")
	if out, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatalf("create main:\n%s", out)
	}
	defer e.stopAll()
	// Over SSH, as an agent or VS Code works.
	if got := e.inVM(t, "main", standardSystem); got != wantSystem {
		t.Errorf("over SSH:\n%s\nwant\n%s", got, wantSystem)
	}
	if got := e.inVM(t, "main", gitUserName); got != "none" {
		t.Errorf("without a Git service, Git has no author from the configuration: user.name = %q", got)
	}
	// In caspian shell, as the developer works.
	stdout, stderr, code := e.shell(t, repo, standardSystem, "main", "--", "bash", "-s")
	if got := strings.TrimSpace(stdout); code != 0 || got != wantSystem {
		t.Errorf("in caspian shell (exit %d):\n%s%s\nwant\n%s", code, got, stderr, wantSystem)
	}
}

func TestTimezone(t *testing.T) {
	// Default: host's time zone when system.timezone is unset.
	// Asia/Tokyo (+0900) has no DST, so its offset and abbreviation never match UTC.
	t.Setenv("TZ", "Asia/Tokyo")
	e := setup(t)
	repo := copyProject(t, e)
	if out, ok := e.created(t, "-C", repo, "create", "main"); !ok {
		t.Fatalf("create main:\n%s", out)
	}
	defer e.stopAll()

	check := `echo "date=$(date +%Z%z) tz=$(cat /etc/timezone 2>/dev/null)"`
	if got := e.inVM(t, "main", check); got != "date=JST+0900 tz=Asia/Tokyo" {
		t.Errorf("over SSH with host TZ=Asia/Tokyo: %q", got)
	}
	stdout, stderr, code := e.shell(t, repo, "", "main", "--", "bash", "-c", check)
	if got := strings.TrimSpace(stdout); code != 0 || got != "date=JST+0900 tz=Asia/Tokyo" {
		t.Errorf("in caspian shell (exit %d): %q %s", code, got, stderr)
	}

	// system.timezone overrides the host's TZ on the next start, and git
	// commits use it.
	addLayer(t, repo, "timezone", "system:\n  timezone: America/New_York\n")
	if out, ok := e.timed(t, "-C", repo, "restart", "main"); !ok {
		t.Fatalf("restart main:\n%s", out)
	}
	got := e.inVM(t, "main", `
		date=$(date +%Z%z)
		tz=$(cat /etc/timezone 2>/dev/null)
		dir=$(mktemp -d)
		git -C "$dir" init -q
		git -C "$dir" config user.name test
		git -C "$dir" config user.email test@example.invalid
		git -C "$dir" commit --allow-empty -q -m tz
		commit_offset=$(git -C "$dir" log -1 --format=%ci | awk '{print $3}')
		rm -rf "$dir"
		echo "date=$date tz=$tz commit=$commit_offset"
	`)
	wantEST := "date=EST-0500 tz=America/New_York commit=-0500"
	wantEDT := "date=EDT-0400 tz=America/New_York commit=-0400"
	if got != wantEST && got != wantEDT {
		t.Errorf("after system.timezone America/New_York: got %q, want %q or %q", got, wantEST, wantEDT)
	}

	// When the image is missing the requested time zone, the guest falls back
	// to UTC with a warning from `caspian restart` and a notice in motd.
	e.inVM(t, "main", "sudo rm -f /usr/share/zoneinfo/Asia/Tokyo")
	addLayer(t, repo, "timezone", "system:\n  timezone: Asia/Tokyo\n")
	out, ok := e.timed(t, "-C", repo, "restart", "main")
	if !ok {
		t.Fatalf("restart main with missing image zone:\n%s", out)
	}
	if !strings.Contains(out, "Asia/Tokyo") || !strings.Contains(out, "falling back to UTC") {
		t.Errorf("restart output missing UTC fallback warning:\n%s", out)
	}
	if got := e.inVM(t, "main", check); got != "date=UTC+0000 tz=Etc/UTC" {
		t.Errorf("with missing image zone: got %q, want date=UTC+0000 tz=Etc/UTC", got)
	}
	motdOut := e.inVM(t, "main", "NO_COLOR=1 caspian-guest motd")
	if !strings.Contains(motdOut, "notice:") || !strings.Contains(motdOut, "Asia/Tokyo") {
		t.Errorf("motd missing time zone fallback notice:\n%s", motdOut)
	}

	// An invalid host TZ (with system.timezone unset) is an error and refuses
	// to start the instance.
	if err := os.Remove(filepath.Join(repo, "caspian.timezone.yaml")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TZ", "Mars/Olympus")
	out, ok = e.timed(t, "-C", repo, "restart", "main")
	if ok || !strings.Contains(out, "Mars/Olympus") {
		t.Errorf("restart with unsupported host TZ: ok=%v, want error naming Mars/Olympus:\n%s", ok, out)
	}
}
