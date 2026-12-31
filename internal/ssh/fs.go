// Files of an instance over its SSH, for `caspian fs`.
//
// [Command] and [Copy] run OpenSSH's ssh and scp with Caspian's configuration, which
// `caspian start` writes, so they use Caspian's key and known hosts.
//
// Key responsibilities:
//
//   - Commands: [Command] returns ssh running a command in an instance, with each argument quoted
//     for the remote shell, so it arrives as it is.
//   - Copies: [Copy] returns scp copying files and folders, through this machine when both ends
//     are instances.

package ssh

import (
	"os/exec"
	"strings"

	"caspian/internal/state"
)

// Command returns ssh running a command in the instance with the given SSH
// name. Each argument reaches the command as it is: they are quoted for the
// remote shell.
func Command(home state.Home, host string, args ...string) *exec.Cmd {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = shellQuote(arg)
	}
	return exec.Command("ssh", "-F", ConfigFile(home), "-o", "BatchMode=yes", host, "--", strings.Join(quoted, " "))
}

// Copy returns scp copying src to dst, folders included; each is a local
// path or host:path.
func Copy(home state.Home, src, dst string) *exec.Cmd {
	args := []string{"-F", ConfigFile(home), "-o", "BatchMode=yes", "-r", "-q"}
	if strings.Contains(src, ".caspian:") && strings.Contains(dst, ".caspian:") {
		// From one instance to another, through this machine.
		args = append(args, "-3")
	}
	return exec.Command("scp", append(args, "--", src, dst)...)
}

// shellQuote quotes a string for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}
