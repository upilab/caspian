# ![Caspian](doc/images/logo.svg)

Caspian runs AI coding agents, such as Claude Code, in virtual machines (VMs) on your own computer, on Linux or on Windows with WSL. The agent is root in the VM and works without asking. Caspian keeps configured service tokens on the host. You choose which folders and destinations the VM can reach.

## Why Caspian

An agent is most useful without waiting for your approval at each step. On your own machine, that is dangerous. The agent can read your SSH keys and documents, and use every token that you have. A hidden instruction in a web page or a package can turn the agent against you.

In Caspian, the agent gets a separate machine instead:

![On your machine, you reach the Linux VM with a shell, SSH, HTTPS and mounts. The VM runs on Cloud Hypervisor and KVM. In it, the AI agent is root with sudo. The VM has your code in /work, an AGENTS.md that tells the agent how to use Caspian, placeholders instead of your tokens, and trust in Caspian's certificate authority (CA). Every connection of the VM goes to the Caspian host service. It applies your network rules, uses its CA only for your services, puts the real token in place of the placeholder, and logs connections until the log fills. Domains that you allow are reached, and everything else is blocked. The rest of your machine stays private and protected: photos, documents, passwords, browser cookies, SSH keys and applications.](doc/images/architecture.drawio.png)

- **The agent can do anything there:** install packages, run servers and break things. `caspian recreate` gives you a new system in seconds, and keeps your code.
- **Configured service tokens stay on the host.** The VM holds placeholders. Caspian puts the real token in the request on your machine, and only in the requests that you allow.
- **The agent reaches only what you name.** Caspian blocks other destinations and logs connection attempts.
- **A VM protects more than a container.** It has its own kernel. [The comparison](doc/understand/how_caspian_works.md#2-why-a-vm) includes the overhead.
- **Your team shares one setup.** A few files in Git describe the VM.
- **Several agents work at once.** Each has its own VM. A VM starts in about a second, and the VMs share one amount of memory.

[How Caspian works](doc/understand/how_caspian_works.md) explains more. Caspian is one program that runs as your user, without root. It works with Claude Code, Codex, OpenCode, pi and agy, with VS Code, and with every editor that uses SSH.

## Overhead

What a VM takes from your machine:

| Resource | Takes |
|---|---|
| **Memory** | About 300 MB for a VM that does nothing, and what your programs use |
| **CPU** | 0.1 % of one CPU when it does nothing. Our test build took about 6 % longer. |
| **Network** | About 1 ms for each new connection, and downloads with more than 2 Gbit/s |
| **Start** | About a second |
| **Disk** | 350 MB for Caspian, and about 800 MB for a VM with Claude Code |

Measured on Ubuntu 26.04. Results depend on your hardware, workload and environment.

## Tech stack

| Layer | Built with |
|---|---|
| **Caspian** | [Go](https://go.dev), [Cobra](https://github.com/spf13/cobra), [YAML](https://yaml.org), [JSON Schema](https://json-schema.org) |
| **Linux VM** | [Linux](https://kernel.org), [OpenSSH](https://www.openssh.com), [Buildah](https://buildah.io) |
| **Connection** | [vsock](https://man7.org/linux/man-pages/man7/vsock.7.html), [nftables](https://netfilter.org/projects/nftables/), [virtiofs](https://virtio-fs.gitlab.io) |
| **Virtualization** | [Cloud Hypervisor](https://www.cloudhypervisor.org), [KVM](https://docs.kernel.org/virt/kvm/index.html) |

Go modules: [Cobra](https://github.com/spf13/cobra), [nftables](https://github.com/google/nftables), [netlink](https://github.com/vishvananda/netlink), [yaml](https://github.com/yaml/go-yaml) and [jsonschema](https://github.com/santhosh-tekuri/jsonschema). [`go.mod`](go.mod) lists all of them.

## Quick start

You need:

- **System:** Linux on x86-64, or Windows 11 with [WSL 2](doc/getting_started.md#14-on-windows-with-wsl). We tested Ubuntu 26.04 both natively and under WSL 2.
- **Processor:** virtualization with KVM. `ls /dev/kvm` finds the file.
- **Memory:** 8 GB or more. A VM gets up to 4 GB unless you say otherwise.
- **Disk:** 30 GB free, more for big projects. The cache for image builds takes several GB by itself.

[Check your machine](doc/getting_started.md#11-check-your-machine) says what to do when something is missing.

1. Install `virtiofsd`, which shares folders with the VM, and give your user access to KVM. On Ubuntu:

   ```sh
   sudo apt install virtiofsd
   sudo usermod -aG kvm $USER
   ```

   Then log out and in again.

2. [Download the latest release](doc/getting_started.md#12-download-it), and install it for your user:

   ```sh
   chmod +x caspian-linux-amd64
   ./caspian-linux-amd64 setup
   ```

3. In a new terminal, create a project:

   ```sh
   mkdir hello && cd hello
   caspian init
   ```

4. Give the VM your Claude subscription. In `caspian.yaml`, under `services:`, remove the `#~` and the space after it from these two lines:

   ```yaml
   services:
     anthropic: {from: module.anthropic.subscription}
     claude-code: {from: module.tools.claude-code}
   ```

   Then make a token, which needs Claude Code on your machine, and store it:

   ```sh
   claude setup-token
   caspian secret set personal anthropic_subscription_token
   ```

   The token stays on your machine. The VM gets a placeholder.

5. Create the VM, which takes a few minutes the first time, and start Claude Code in it. It does not ask before each step, because the VM is the limit:

   ```sh
   caspian create
   caspian shell -- claude --dangerously-skip-permissions
   ```

`caspian net log main` shows recorded connections. A `full` event means logging stopped until the next start. [Getting started](doc/getting_started.md) explains each step, and how to give the agent access to your code or join the project of your team.

## Documentation

1. [Getting started](doc/getting_started.md): install Caspian, set up your project or join your team's
2. [Configuration](doc/configuration.md): what the VM gets, with examples to copy
3. [Caspian CLI](doc/cli.md): every command
4. [Troubleshooting](doc/troubleshooting.md): when something fails
5. [Understand Caspian](doc/understand.md): how it works, what the agent can access, and what a VM keeps

## What comes next

- Support for macOS

## License

Caspian is under the [Apache License 2.0](LICENSE).

Copyright 2026 Gonçalo Salazar and Vasco Rio.

The licenses of the work of others in it are in [licenses/](licenses): one file for `caspian`, and one for the programs in the VM.

To change Caspian itself, see [Contributing](CONTRIBUTING.md).
