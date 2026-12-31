// The kinds of connection to an instance.
//
// An instance that is not in the background runs while it has a connection. The connections
// themselves need Linux (presence_linux.go).

package instance

// The kinds of connection that a caspian process holds, as `caspian status` and `caspian stop`
// name them.
const (
	KindShell = "shell" // a `caspian shell`
	KindSSH   = "ssh"   // an SSH session through `caspian ssh-proxy`: ssh, scp, VS Code
	KindMount = "mount" // a `caspian fs mount`
)

// ConnectionEnv tells `caspian ssh-proxy` the kind of the connection it holds, when Caspian
// itself started the SSH session: [KindMount] for `caspian fs mount`.
const ConnectionEnv = "CASPIAN_CONNECTION"
