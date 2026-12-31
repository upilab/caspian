[Home](../README.md) > Getting started

# Getting started

After this page, an AI agent works in a VM on your machine. It takes about 15 minutes.

**Contents:**

- [1. Install Caspian](#1-install-caspian)
  - [1.1 Check your machine](#11-check-your-machine)
  - [1.2 Download it](#12-download-it)
  - [1.3 Set it up](#13-set-it-up)
  - [1.4 On Windows, with WSL](#14-on-windows-with-wsl)
- [2. Set up your project](#2-set-up-your-project)
  - [2.1 Create the project](#21-create-the-project)
  - [2.2 Add Claude](#22-add-claude)
  - [2.3 Give access to your code](#23-give-access-to-your-code)
  - [2.4 Create the VM](#24-create-the-vm)
- [3. Join the project of your team](#3-join-the-project-of-your-team)
- [4. Work with the agent](#4-work-with-the-agent)
- [5. Update or remove Caspian](#5-update-or-remove-caspian)
- [6. Next](#6-next)

Run the commands on your own machine, the *host*, unless a step says "in the VM".

## 1. Install Caspian

Caspian installs for your user, without root.

### 1.1 Check your machine

| You need | Check it with | When it is missing |
|---|---|---|
| Linux on x86-64, or [Windows with WSL](#14-on-windows-with-wsl) | `uname -sm` prints `Linux x86_64` | Caspian does not run there |
| KVM, the virtual machines of Linux, and your user in its group `kvm` | `test -w /dev/kvm && echo ok` prints `ok` | `sudo usermod -aG kvm $USER`, then log in again. Without a file `/dev/kvm`, turn on virtualization in the firmware (BIOS) |
| `virtiofsd`, for shared folders. It needs no group | `ls /usr/libexec/virtiofsd` on Ubuntu | `sudo apt install virtiofsd` |
| 30 GB of free disk, more for big projects | `df -h ~` | [Put Caspian's big folders on another drive](configuration/files.md) |

Caspian is tested on Ubuntu 26.04.

### 1.2 Download it

Caspian's releases are on [GitHub](https://github.com/upilab/caspian/releases).

1. Download the latest one, with its checksums and their signature:

   ```sh
   mkdir -p ~/caspian-download && cd ~/caspian-download
   for file in caspian-linux-amd64 SHA256SUMS SHA256SUMS.sig; do
     curl -fLO "https://github.com/upilab/caspian/releases/latest/download/$file"
   done
   ```

2. Check that it comes from Caspian's developers. This is their public key:

   ```sh
   cat > caspian.pem <<'EOF'
   -----BEGIN PUBLIC KEY-----
   MCowBQYDK2VwAyEADj6NErJ8m1wd3NuvomA13+OLoe3aN7KPIsdGjrFBLic=
   -----END PUBLIC KEY-----
   EOF
   base64 -d SHA256SUMS.sig > signature
   openssl pkeyutl -verify -pubin -inkey caspian.pem -rawin -in SHA256SUMS -sigfile signature
   sha256sum --check --ignore-missing SHA256SUMS
   ```

   ```text
   Signature Verified Successfully
   caspian-linux-amd64: OK
   ```

   When you see anything else, do not run the file.

You do this once. `caspian self-update` makes the same checks by itself.

### 1.3 Set it up

```sh
chmod +x caspian-linux-amd64
./caspian-linux-amd64 setup
```

`setup` checks your machine first. When something is missing, it names the command that fixes it and installs nothing. Then it asks:

| Question | Enter means |
|---|---|
| Add `~/.local/bin` to your `PATH`? Only when it is not there | Yes |
| How much memory may Caspian's VMs use together? | The value in brackets, about 4 GB less than your machine has |
| Your name and your email, for the commits in the VMs | Those of your Git configuration |
| Add a line to `~/.ssh/config`, so that `ssh` and VS Code reach the VMs by name? | No. Type `y` for yes |

Open a new terminal, so that your shell finds `caspian`. `caspian doctor` checks the machine again at any time.

### 1.4 On Windows, with WSL

Caspian was tested and works in WSL 2 under Windows 11.

1. [Install WSL](https://learn.microsoft.com/windows/wsl/install) with Ubuntu 26.04. In PowerShell, `wsl --list --verbose` must show version 2 for it.
2. Open Ubuntu, and run every command of these pages there. When `/dev/kvm` is missing, turn on `nestedVirtualization` in the [settings of WSL](https://learn.microsoft.com/windows/wsl/wsl-config).
3. Keep your projects in your Ubuntu home directory, and not under `/mnt/c`.

## 2. Set up your project

### 2.1 Create the project

Make a folder for the project, and let Caspian fill it:

```sh
mkdir -p ~/caspian-projects/hello && cd ~/caspian-projects/hello
caspian init
```

This folder is the *setup repository*. It says what the VM gets, and the agent cannot see or change it. Your code does not go here: it lives in the VM.

### 2.2 Add Claude

This uses your Claude subscription. For an API key, see [Use Claude](configuration/anthropic.md). For Codex, OpenCode, pi or agy, see [Install tools and packages](configuration/tools.md).

1. Open `caspian.yaml` in your editor. Under `services:`, remove the `#~` and the space after it from these two lines:

   ```yaml
   services:
     anthropic: {from: module.anthropic.subscription}
     claude-code: {from: module.tools.claude-code}
   ```

   The first gives the VM access to Claude, and the second installs Claude Code.

2. Make a token for your subscription. This needs Claude Code on the host:

   ```sh
   claude setup-token
   ```

3. Store the token. Paste it at the first question, and press Enter at the second:

   ```sh
   caspian secret set personal anthropic_subscription_token
   ```

   The token stays on the host. The VM gets a placeholder, which is useless elsewhere.

### 2.3 Give access to your code

The agent needs a token for your Git server, to clone your code and to push changes. On GitLab:

1. [Make a token for the agent](configuration/gitlab.md#1-make-a-token-for-the-agent), with the role Developer, so that your protected branches stay protected.
2. In `caspian.yaml`, remove the `#~` and the space after it from the line `gitlab:`.
3. Store the token:

   ```sh
   caspian secret set personal gitlab_token
   ```

For another Git server, such as GitHub, [describe it in a few lines](configuration/your_own_service.md#4-other-cases).

### 2.4 Create the VM

```sh
caspian config check
caspian create
```

The first command finds mistakes and missing tokens. The second builds the project's image the first time, which takes a few minutes:

```text
     Built  personal/hello:1  57 s, 809 MB
   Created  personal.hello.main  personal/hello:1 · ssh hello.main.caspian
```

> [!TIP]
> Put the setup repository in Git, where the token of the agent has no access. Your team then gets the same VM.

## 3. Join the project of your team

Your team has a setup repository: a Git repository with a `caspian.yaml`. With it, you get the same VM as your team, with your own tokens.

1. Clone the setup repository. Its name often ends in `-caspian`:

   ```sh
   git clone https://gitlab.example.com/team/shop-caspian.git && cd shop-caspian
   ```

   > [!WARNING]
   > Read `caspian.yaml` before you go on, as you read a script before you run it. It decides which folders of your machine the VM sees, and which servers it reaches.

2. Ask Caspian what your machine lacks:

   ```sh
   caspian config check
   ```

   It reports configuration errors and missing tokens. It cannot decide whether the permissions are safe for this project.

   > [!WARNING]
   > After adding any missing org files, run `caspian config show main` on the host. Before supplying credentials or creating the VM, review the allowed destinations, services and shared folders. Check that the project needs each permission.

   Fix each error and run `caspian config check` again:

   | It says | Do this |
   |---|---|
   | `the project's org, acme, is not on this machine` | `caspian org add acme`. When your team has files for the org, such as `org.yaml`, copy them to `~/.caspian/orgs/acme/` |
   | `the configuration uses a secret that is not stored yet: gitlab_token` | `caspian secret set acme gitlab_token`, with a token of your own |

3. Create the VM:

   ```sh
   caspian create
   ```

Your own changes, such as more memory, go in `caspian.local.yaml` beside `caspian.yaml`. Git ignores that file, so your team does not get them.

## 4. Work with the agent

1. Open a shell in the VM. It starts in about a second:

   ```sh
   caspian shell
   ```

2. In the VM, start Claude Code without its questions before each step. The VM is the limit, so the agent can work freely:

   ```sh
   claude --dangerously-skip-permissions
   ```

   The first time, it asks twice. Choose *Yes, I trust this folder*, and then *Yes, I accept*. Both times, *No, exit* is selected first.

3. Ask the agent something, such as "What can you do in this VM?", or "Clone `https://gitlab.com/<group>/<project>.git` and explain it to me".

The agent can install packages and change the system of the VM, but cannot reach your files, and reaches only the servers that the configuration allows.

## 5. Update or remove Caspian

`caspian self-update` installs the latest release. An instance that runs keeps its version until `caspian restart`.

`caspian setup --remove` removes Caspian. It lists the folders that it will delete, and asks you to type `caspian`. The setup repositories of your projects stay.

> [!CAUTION]
> `caspian setup --remove` deletes all your instances with the work in them, the images and the stored tokens. Push or copy your work first.

## 6. Next

- [Configuration](configuration.md): give the VM more tools, services and memory
- [Caspian CLI](cli.md): the commands for every day, and all others
- [For an AI agent](agents.md): your agent can read this page, and guide you
