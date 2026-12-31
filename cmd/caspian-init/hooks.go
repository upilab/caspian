//go:build linux

// The image's boot hooks.
//
// The guest runs each executable in /etc/caspian/boot.d/ at every boot, in name order and as
// root, once the system is mounted and configured and before sshd starts, so hooks can start
// services or prepare the system before anyone logs in. A hook gets 30 seconds; one that fails or
// runs too long is logged and the boot goes on.
//
// Key responsibilities:
//
//   - Selection: runs the regular files of boot.d in name order; skips hidden files and editor
//     backups (a name ending in ~), and logs the files that are not executable.
//   - Running: each hook runs as root in /, with a fixed PATH, HOME and LANG, in its own process
//     group, so a timeout stops it with what it started; its output goes to the guest's log.
//   - Log: how long each hook ran, or why it failed or was stopped.

package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// bootHooks is the folder of the image's boot hooks.
const bootHooks = caspianEtc + "/boot.d"

// bootHookTimeout is how long one hook may run; then it is stopped, with the
// processes of its group, and the boot goes on.
var bootHookTimeout = 30 * time.Second

// hookEnvironment is a hook's environment: the usual PATH and root's home.
var hookEnvironment = []string{
	"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
	"HOME=/root",
	"LANG=C.UTF-8",
}

// runBootHooks runs each executable file of dir in name order, skipping
// hidden files and editor backups (a name ending in ~). A hook that fails or
// runs too long is logged and the boot goes on, so a broken hook never keeps
// the developer out.
func runBootHooks(dir string) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		logf("boot hooks: %v", err)
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, "~") {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, name))
		switch {
		case err != nil || !info.Mode().IsRegular():
			continue
		case info.Mode().Perm()&0o111 == 0:
			logf("boot hook %s: not executable, skipped", name)
		default:
			runBootHook(filepath.Join(dir, name), name)
		}
	}
}

// runBootHook runs one hook, its output going to the guest's log. The output
// is the log itself, not a pipe, so a service the hook leaves running does
// not keep the boot waiting.
func runBootHook(path, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), bootHookTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path)
	cmd.Dir, cmd.Env = "/", hookEnvironment
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	// Its own process group, so a hook that runs too long is stopped with
	// what it started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	start := time.Now()
	err := cmd.Run()
	switch {
	case ctx.Err() != nil:
		logf("boot hook %s: stopped after %s; the boot goes on", name, bootHookTimeout)
	case err != nil:
		logf("boot hook %s: %v; the boot goes on", name, err)
	default:
		logf("boot hook %s: done in %.1f s", name, time.Since(start).Seconds())
	}
}
