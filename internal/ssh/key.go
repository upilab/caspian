// Package ssh holds Caspian's SSH material.
//
// This file makes Caspian's own key pair with ssh-keygen on first use. The key logs in as dev in
// every instance, so the user's keys never reach a VM.
//
// Key responsibilities:
//
//   - Key: [PublicKey] returns Caspian's public key, and creates the ed25519 key pair with
//     ssh-keygen the first time.
//   - Configuration: Caspian's SSH configuration and the line that includes it in ~/.ssh/config
//     ([WriteConfig], [AddInclude]).
//   - Host keys: the SSH names of instances and the host keys their guests report
//     ([ValidHostKey], [KnownHostsLine]).
//   - Files: ssh and scp commands for `caspian fs` ([Command], [Copy]), and SSHFS mounts of an
//     instance's folders ([Mount], [Unmount]).
package ssh

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"caspian/internal/state"
)

// PublicKey returns Caspian's public key, creating the key pair with
// ssh-keygen on first use.
func PublicKey(home state.Home) (string, error) {
	key := home.SSHKey()
	if _, err := os.Stat(key); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
			return "", err
		}
		out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "caspian", "-f", key).
			CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("create Caspian's SSH key with ssh-keygen: %v: %s", err, out)
		}
	}
	data, err := os.ReadFile(key + ".pub")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}
