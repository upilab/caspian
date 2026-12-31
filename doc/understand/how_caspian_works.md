[Home](../../README.md) > [Understand Caspian](../understand.md) > How Caspian works

# How Caspian works

Caspian runs an AI agent in a virtual machine (VM) on your computer. The agent has full control inside the VM. You decide which folders, websites and services are available from there.

![On your machine, you reach the Linux VM with a shell, SSH, HTTPS and mounts. The VM runs on Cloud Hypervisor and KVM. In it, the AI agent is root with sudo. The VM has your code in /work, an AGENTS.md that tells the agent how to use Caspian, placeholders instead of your tokens, and trust in Caspian's certificate authority (CA). Every connection of the VM goes to the Caspian host service. It applies your network rules, uses its CA only for your services, puts the real token in place of the placeholder, and logs connections until the log fills. Domains that you allow are reached, and everything else is blocked. The rest of your machine stays private and protected: photos, documents, passwords, browser cookies, SSH keys and applications.](../images/architecture.drawio.png)

1. **You connect to the VM** with a shell, SSH, an editor or a browser.
2. **The agent works inside the VM** as root, and can install packages, run servers and change the system.
3. **Caspian checks every connection** that leaves the VM, and allows only the destinations in your configuration.
4. **Your service tokens stay on your machine.** The VM only has placeholders. Caspian replaces them with the real tokens when a request leaves the VM.

## 1. How a request gets its token

The agent uses the usual tools and addresses, such as `git push`, and does not need to know about Caspian. This is what happens when the agent contacts GitLab:

![The AI agent in the VM sends a request with the placeholder to the Caspian host service. Caspian checks whether your rules allow it, takes the real token on your machine, and sends the same request with the real token to GitLab. The answer goes back to the agent, without the token.](../images/token.drawio.png)

> [!WARNING]
> The agent cannot read the token, but can use it. If the token allows deleting a repository, the agent can delete it. Create a separate token for the agent, with only the permissions that the work needs.

## 2. Why a VM

You could also run the agent directly on your machine, or in a container. This is how they compare:

| | On your machine | In a container | In Caspian |
|---|---|---|---|
| **Isolation** | None | Shares the kernel of your machine | A VM with its own kernel |
| **Files** | Everything that you can read | The folders that you mount | The folders that you share |
| **Tokens** | All of yours | The ones that you pass in | Placeholders. The real tokens stay on your machine |
| **Network** | Unrestricted | Unrestricted by default | Only the destinations that you allow, with a log |
| **System changes** | Stay on your machine | Stay in the container | Stay in the VM, and `caspian recreate` undoes them |
| **Overhead** | None | Very low | About 300 MB of memory, and builds take about 6 % longer |

[Security](security.md) describes the protection in detail, and its limits.
