[Home](../README.md) > Troubleshooting

# Troubleshooting

Start with the part that fails. Each check names the cause, and most name the command that fixes it.

**Contents:**

- [1. Common messages](#1-common-messages)
- [2. An instance does not start](#2-an-instance-does-not-start)
  - [2.1 What doctor says](#21-what-doctor-says)
  - [2.2 What start says](#22-what-start-says)
  - [2.3 The VM starts, and then nothing](#23-the-vm-starts-and-then-nothing)
- [3. A connection or a login fails](#3-a-connection-or-a-login-fails)
  - [3.1 Replace a token](#31-replace-a-token)
  - [3.2 The program sends no token](#32-the-program-sends-no-token)
  - [3.3 A program does not trust the certificate](#33-a-program-does-not-trust-the-certificate)
- [4. The VM is slow](#4-the-vm-is-slow)
- [5. Report a problem](#5-report-a-problem)

![What fails, and the command to start with. A caspian command reports an error: caspian doctor and caspian config check. The instance does not start or is slow: caspian status main and caspian logs main. A connection from the VM or a login to a service fails: caspian net log main, which shows recorded connections and decisions.](images/troubleshooting.drawio.png)

Inside the VM, `/etc/caspian/config.yaml` shows what it received at its last start. Run these inspection commands on the host in the project's folder:

| Command | Tells you |
|---|---|
| `caspian doctor` | Whether this machine can run Caspian |
| `caspian config check` | The first mistake in the configuration, with its file and line, and the secrets that are missing |
| `caspian config show main` | The configuration for the next start, and the file that each value comes from |
| `caspian status main` | Whether it runs and why, its memory, disks and ports |
| `caspian net log main` | Recorded connections: allowed, blocked or failed, and the rule that decided |
| `caspian logs main` | What the VM printed when it started, and what its services reported |

## 1. Common messages

In the VM:

| Message | Cause | Fix, on the host |
|---|---|---|
| `Could not resolve host: example.org` | DNS did not return a usable address | Check the [DNS decision](#3-a-connection-or-a-login-fails) in `caspian net log main` |
| `the token for gitlab.com was rejected` | The token expired, or was not stored completely | [Replace the token](#31-replace-a-token) |
| `this request cannot carry the service token` | The service's rules refuse this request, such as one that creates a token | Usually nothing: the rules protect your account. `caspian net log main` names the rule |

On the host:

| Message | Cause | Fix |
|---|---|---|
| `the configuration uses a secret that is not stored yet: gitlab_token` | A service needs a token | `caspian secret set personal gitlab_token` |
| `resources has no key memroy; did you mean memory?` | A typing mistake | Correct the line that the message names |
| `the key services is written twice` | You pasted a second `services:` | Move its entries under the first one |
| `a value that starts with * needs quotes` | YAML reads `*` in its own way | Write `"*.example.org"` |
| `has 1 connection open: shell` | A shell or an editor uses the instance | Close it, or add `--now` to close it from here |

Without a message:

| What you see | Cause | Fix |
|---|---|---|
| The VM stopped when you closed the terminal | You closed the last connection | [Keep the instance running](understand/instances.md#2-keep-an-instance-running) with `caspian start main`. This does not preserve the terminal session |
| You changed the configuration, and nothing is different | Most changes need a restart. Some require a new image | Check [What applies a change](configuration/keys.md#1-what-applies-a-change) before restarting or recreating the VM |
| A package that you installed is gone | `caspian recreate` made the system new | [Add it to the project's Containerfile](configuration/tools.md#2-packages) |
| Docker, `ping`, IPv6 or `systemctl` do not work | The VM differs from your machine there | [What to do instead](understand/vm_differences.md) |

## 2. An instance does not start

Run these in this order, and stop at the first that reports something:

```sh
caspian doctor
caspian config check
caspian start main
```

### 2.1 What doctor says

| It says | Fix |
|---|---|
| `/dev/kvm does not exist` | Switch on virtualization in the BIOS: *VT-x*, *AMD-V* or *SVM*. In a VM, its host must allow nested virtualization |
| `cannot open /dev/kvm` | `sudo usermod -aG kvm "$USER"`, then log out and in |
| `virtiofsd` is `not installed` | `sudo apt install virtiofsd` |
| A warning at `memory limit` | `caspian setup --memory 8GB`, with a size that leaves your own programs enough |
| A component is missing, or its checksum is wrong | `caspian setup` downloads it again |

### 2.2 What start says

| Message | Fix |
|---|---|
| `… is missing on the host. Run with --create-mount-folders to create it.` | The shared folder does not exist. Make it, or correct its name in `mounts.folders` |
| `… has no instance other` | Declare it under `instances:`: `other: {}` |
| `the Containerfile … changed since it was built` | Only a warning. Raise the version in `project.image`, then `caspian recreate main` |
| `… needs at least 5GB (its memory_min), but only 1GB of limits.memory (6GB) is free` | Another instance keeps the memory. Stop it, lower the `memory_min` of one of them, or raise `limits.memory` in `~/.caspian/host.yaml` |

### 2.3 The VM starts, and then nothing

A start takes about a second. After a minute, Caspian stops the VM and says `the instance did not boot within 1m0s`. Look at what the VM printed:

```sh
caspian logs main
```

| Part of the output | Look for |
|---|---|
| `caspian-init` | The VM's own messages. The last lines name the step where it stopped |
| `cloud-hypervisor` | Errors of the hypervisor. A line with `WARN` is normal |
| `host process` | Errors of the network and the services |

**The VM starts but a service is missing.** Check that its script in `/etc/caspian/boot.d/` is executable and runs after its dependencies in alphabetical order. Look for failures and 30-second timeouts in `caspian logs main`. Boot continues after a script fails.

Common causes of a failed start:

- **A script in `/etc/caspian/boot.d/` does not end.** Start long work in the background with `&`.
- **The project's image is broken.** Remove your last change in the Containerfile, raise the version, and run `caspian recreate main`.
- **The machine is overloaded.** Stop other VMs and try again.

> [!TIP]
> To check whether the project or the machine is the cause, make an empty project beside it with `caspian init` and `caspian create`. When that one starts, the project is the cause.

## 3. A connection or a login fails

Run this on the host, then try the connection again inside the VM:

```sh
caspian net log main --follow
```

```text
20:41:05  blocked  dns         example.net  no allow rule names it
```

The columns are the time, the decision, the kind, the destination and the reason. A `dns` line asks for the address of a name, a `connection` line opens a connection, and a `service` line is a request to a server that gets a token.

At 64 MiB of new entries in one run, Caspian records a `full` event and stops logging. It cannot recover missed events. When it is safe to end running programs, close connections and run `caspian restart main` on the host. Check `caspian net log main --follow` for new entries.

| DNS decision | Meaning | Next step |
|---|---|---|
| `blocked` | Caspian refused the query | Check network rules |
| `failed` | Caspian could not complete the DNS exchange | Check host DNS connectivity |
| `allowed` | Caspian permitted the query | Check whether the hostname resolves on the host |

| The log says | Cause | Fix |
|---|---|---|
| `blocked  dns … no allow rule names it` | No rule for this name | [Add a rule](configuration/allow_a_destination.md) |
| `blocked  connection … no allow rule for …` | The name is allowed, but not this port, or the program uses an address | Add `tcp://<name>:<port>` |
| `blocked  connection … "*" covers only the public internet` | The destination is on your own network | Name it in a rule of its own: `tcp://192.168.1.50:22` |
| `blocked  service … no http.allow rule matches` | The token is not allowed for this request | The log may omit the method and path. Check client diagnostics or the service's API documentation before changing `http.allow` |
| `blocked  service … matched http.block` | The service forbids this request on purpose | Usually nothing. Such requests make or show tokens |
| `blocked  service … the placeholder of service … was sent to another host` | The program sent the placeholder to a server that is not in `http.hosts` | Correct the address that the program uses |
| `failed  service … the server rejected the token` | The token is wrong, expired, or has too few rights | [Replace it](#31-replace-a-token) |
| `allowed  service … (without the placeholder: sent as it is)` | The program sent no token | See [the program sends no token](#32-the-program-sends-no-token) |
| `allowed`, and it still fails | Caspian let it pass. The server or the name is the problem | Try the same from the host |
| Nothing at all | The connection never left the VM: the program uses UDP or IPv6, or connects to the VM itself | [What to do instead](understand/vm_differences.md) |

`caspian net log main --suggest` suggests network rules for eligible blocked destinations. It cannot explain every refusal.

> [!WARNING]
> Review each suggestion. Only allow destinations the agent needs.

### 3.1 Replace a token

Replacing an org secret affects **every project and instance that uses it**. Check references before changing it. For one project, consider a [separate secret](configuration/gitlab.md).

On the host, `caspian secret ls` in a project shows available secrets and their usage in that project only (`USED`). `caspian secret ls personal` lists secrets stored in the org without usage. Neither shows values.

1. Make a new one on the server.
2. Store it under the same name, which `caspian secret ls personal` shows:

   ```sh
   caspian secret set personal gitlab_token
   ```

3. Try again. No restart is needed.

A token is one line without spaces. When it still fails, check on the server that it has the right scope and role, and access to this project.

### 3.2 The program sends no token

The VM has only a placeholder, in a variable such as `GITLAB_TOKEN`. The program must send it.

- **Is the variable there?** Run `echo $GITLAB_TOKEN` in the VM. When it is empty, the entry is new: `caspian restart main`.
- **Does another login win?** A login in your home directory comes first for some programs, such as `glab auth login`. Remove it in the VM.
- **Does it use the right header?** For a [service of your own](configuration/your_own_service.md), the header must be in `http.headers`. Without that key, it is `Authorization`.
- **Is it Git over SSH?** The VM uses HTTPS only. Change the address:

  ```sh
  git remote set-url origin https://gitlab.com/acme/shop-web.git
  ```

### 3.3 A program does not trust the certificate

A program that does not use the system's certificates refuses a service's server, with a message such as `unknown authority`. Caspian answers for these servers with a certificate of its own, which the VM's system trusts. The variables `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE` and `NODE_EXTRA_CA_CERTS` name the file for most programs. For another one, name `/etc/ssl/certs/ca-certificates.crt` in its own setting. Never switch the check off.

## 4. The VM is slow

```sh
caspian status main
```

| You see | Cause | Fix |
|---|---|---|
| `load` near 100 % | The VM needs more CPUs, or a program runs away. The list `processes` names it | End the program, or raise `resources.cpu` |
| `memory` nearly full | The programs need more | Raise `resources.memory`, or stop another instance |
| `memory` with less than `recommended` | Other VMs use the memory | Stop one, or raise this one's `memory_min` |
| `work + home` nearly full | The disk is full | Delete what is not needed, or raise `resources.disk` |

[Give the VM more memory, CPUs or disk](configuration/resources.md) has the lines. When `status` shows nothing special:

- **Many small files in a shared folder are slow,** such as with `git status`, `npm install` or a build. Every file goes through the host. Keep the code in `/work`, and use the shared folder for documents and results.
- **`Too many open files in system` in a shared folder** means that a program looked at very many files there. Run `sudo sysctl vm.drop_caches=2` in the VM, which closes them. Then keep big folders in `/work`, and exclude them in VS Code's `files.watcherExclude` and `search.exclude`.
- **The first build after `caspian recreate`** is slower, because the system is new. The caches in your home directory stay.
- **A build that used to be fast** may need more memory than the VM has. In the VM, `free -h` shows more than a little under `used` in the line `Swap`.
- **A slow download** may be slow on the host too. Try the same one there.

When the whole machine is slow, the VMs and your own programs need more memory than it has:

1. `caspian status` shows which instances run. Stop those that you do not use.
2. Lower `limits.memory` in `~/.caspian/host.yaml`, so that your own programs keep enough. The next start or stop of an instance applies it.
3. Check that no instance has a `resources.memory` above `limits.memory`.

## 5. Report a problem

[Open an issue](https://github.com/upilab/caspian/issues/new) on GitHub. Say what you did, what you expected and what happened, and add these three outputs:

```sh
caspian --version
caspian doctor
caspian logs main
```

> [!WARNING]
> An issue is public. Read the logs before you send them: they can name your servers and projects, and they hold what the programs in the VM printed.

If the VM could do something that your configuration does not allow, it is a security problem. [Report it privately](https://github.com/upilab/caspian/security/advisories/new), and not as an issue.
