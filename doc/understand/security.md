[Home](../../README.md) > [Understand Caspian](../understand.md) > Security

# Security

A web page, a package or a repository can contain hidden instructions that turn an agent against you. Caspian therefore does not rely on the good behavior of the agent. The VM sets the limits.

![The agent is root in the Linux VM. A shared folder, a port, the network rules and the real token of a service are the only ways out, and each exists because you opened it. The agent uses the token, and never reads it. The rest of your machine is never open, and stays private and protected.](../images/security.drawio.png)

## 1. What is protected

| What | How |
|---|---|
| **Your service tokens** | They stay on your machine. The VM only has placeholders, which are useless anywhere else |
| **Your files and applications** | The agent sees only the folders that you share |
| **Your network** | The VM reaches only the destinations that you allow. `"*"` allows the public internet, but not your own network or machine |
| **Your other VMs** | VMs cannot reach each other. Orgs share nothing, unless you [allow it](../configuration/separate_orgs.md#2-what-stays-separate) |
| **Your configuration** | It stays on your machine. The agent can read the settings of the VM, but cannot change them |
| **Your terminal** | Caspian removes control characters from the logs and messages that it prints. A shell or an SSH session behaves like any remote terminal |

To see what the VM tried to reach, run `caspian net log main`. The log of a run ends at 64 MiB: see [how to start it again](../troubleshooting.md#3-a-connection-or-a-login-fails).

## 2. What each permission allows

Every permission can also be misused. Check this table before you add one:

| If you add | The agent can |
|---|---|
| [A service with a token](../configuration/your_own_service.md) | Do everything on that service that the token and your rules allow, but only while the VM runs |
| [A destination](../configuration/allow_a_destination.md) | Send any data from the VM there, including your code |
| The destination `"*"` | Send that data anywhere on the public internet |
| [A shared folder](../configuration/shared_folder.md) | Change every file in it. If you run a script from this folder, you may run code that the agent wrote |
| [A port](../configuration/ports.md) | Show you a web page. Your browser runs it on your machine, where Caspian's network rules do not apply |
| [VS Code with Remote-SSH](../configuration/editor.md#2-with-remote-ssh) | Influence VS Code on your machine, which can run commands there |

> [!WARNING]
> Caspian controls where data goes, but not which data. Allow a destination only if it may receive everything in the VM.

## 3. What is not protected

- **Everything that the token allows.** Use a separate token with few permissions and an expiration date, and protect your main branch on the server.
- **Secrets in the answers of a service.** An allowed request can return other credentials, signed URLs or CI secrets. Limit the requests as well as the token.
- **Code that leaves the VM.** Review what the agent wrote before you run it anywhere else.
- **Vulnerabilities in KVM, the hypervisor or the processor.** Keep your system up to date.
- **The memory of your machine.** A VM can use all of its `resources.memory`, even when other VMs need it. If you do not trust a VM, keep the total of all running VMs below `limits.memory`.

## 4. Recommendations

1. **Create a separate token for each service,** only for the agent.
2. **Start with few permissions.** Add one when the log shows that something necessary was blocked.
3. **Never share the setup repository** with the VM, and never give the agent a token that can push to it.
4. **Check the log** after the agent worked with unfamiliar content.
5. **Reset the VM when in doubt.** `caspian recreate` replaces the system, but keeps `/work` and your home directory. If you no longer trust the VM at all, delete it with `caspian rm`.
