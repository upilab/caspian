# Changelog

What changes for you with each version of Caspian. 0.1.0 and 0.1.1 were not public.

## Unreleased

## 0.2.0 (2026-12-31)

### Added

- Caspian is open source, under the Apache License 2.0. Its releases are on GitHub, and `caspian setup` and `caspian self-update` download them without a token.
- User documentation, from the first installation to every configuration key. A release carries it: read it in `~/.caspian/README.md` on your machine, and in `/opt/caspian/share` in the VM, where the agent finds it too.
- `licenses/` names the work of others in Caspian's programs, with the license of each: one file for `caspian`, and one for the programs in the VM.

### Changed

- The file that describes a project's image is a `Containerfile`. In your setup repository, rename `caspian/image/Dockerfile` to `Containerfile`, write `containerfile: ./caspian/image/Containerfile` in place of the key `dockerfile` in `caspian.yaml`, and raise the version in `project.image`. An org with a base of its own renames `~/.caspian/orgs/<org>/base/Dockerfile` too.
- Releases are signed with a new key, so `caspian self-update` of 0.1.0 and 0.1.1 refuses this version. Download it, and run its `setup` once.
- `caspian setup` over another version is an update: it also removes what the older version leaves behind. This is how you install a release candidate or a local build. `caspian self-update --local` is gone.

### Security

- `caspian self-update` never installs a version older than the running one, and refuses the files of an old release that are offered as a new one.

## 0.1.1 (2026-12-22)

### Added

- `caspian-guest`, Caspian's program in the VM, installs the AI tools: agy, Claude Code, Codex, OpenCode and pi, and the everyday tools of `developer-basic`. `caspian-guest tools install`, `update`, `list`, `status`, `edit`, `reset` and `diff` work in an image build and in the VM. An entry's `tools` names the tools, each with its options, such as a version.
- A welcome at each login in the VM, which names the configured tools that are missing and says when the instance stops with your last connection.
- The VM has the host's time zone at every start, so `date`, logs and commit times match the host. `system.timezone` chooses another one.
- Schemas for editors: every configuration file names its schema, so an editor completes and checks it. Each project gets its own `caspian/.caspian.schema.json`, with the names of its entries, modules and secrets.
- The memory balance: `resources.memory` is the memory an instance should have and `resources.memory_min` the least it runs with. Caspian balances the memory between the running VMs at each start and each stop, so an image build or a second instance uses memory that a running instance does not use.
- A running instance that runs low gets memory from the instances that do not use theirs, in about ten seconds, and the instances stay within `limits.memory`.
- A swap for each instance, new at every start, so an instance can always use its recommended memory, more slowly, when no other instance can give. `caspian status` marks an instance that swaps.
- The background and connections: an instance runs while it is in the background or has a connection. `caspian start` puts it in the background until `caspian stop`. `caspian shell` and `ssh` start a stopped instance, which stops when its last connection closes. `caspian stop --now` closes the connections.
- `caspian status` shows, for each running instance, a bar of its load of the last minute and a bar of the memory it occupies. `caspian status <name>` has the numbers, the disks and the network.
- Git's author from the configuration: `user.name` and `user.email`, in a project with a Git service. `~/.caspian/host.yaml` sets them for every org and project on the machine; an `org.yaml`, a project's file or an instance's section changes them, and an entry's `git.user` sets the author for the repositories on that entry's hosts.
- `caspian setup` asks for your name and email, proposing those of your Git configuration, or takes them from the new options `--name` and `--email`. A project with a Git service and no author prints a warning, and the agent's instructions tell it to ask you, not to choose one.
- Rules for what a service's token is used for: `http.allow` and `http.block` of an HTTP service name the requests that get the token, and a matching `block` always wins. The guide has a new section, *Protect a service's token*.
- `module.anthropic.api` also supports Message Batches, Files and Skills.
- A boot that fails: an instance that does not report within one minute that it booted is stopped, and the logs of that boot are kept in `failed-boot/` of its run folder.
- The guide recommends a folder that you and the agents share: `shared/` in the setup repository, mounted at `/work/shared`. `caspian init` shows the mount as an example in `caspian.yaml`.

### Changed

- The configuration is YAML, and nothing reads the `.toml` files any more: `~/.caspian/host.yaml`, an org's `org.yaml`, a project's `caspian.yaml`, the `caspian.<name>.yaml` files beside it and `caspian.local.yaml`. Convert your setups by hand: `caspian config defaults` shows the built-in modules.
- What a project gets comes in named entries under `services`, each filled by a module with `from` and `with`. The built-in modules take the place of the features, and `build.services` holds what image builds may reach. Instances are declared under `instances`.
- A setup repository has `caspian.yaml` and `.gitignore` at the top, and the image's folder and `AGENTS.md` in its `caspian/` folder. No mount may share `caspian/`.
- `project.org` is required in `caspian.yaml`: add `org: personal` under `project` to a project that named no org. A project whose org is not on the machine does not load, and says that `caspian org add <org>` creates it.
- `caspian up`, `down` and `ps` are `caspian start`, `stop` and `status`, with no aliases: change the scripts that call them.
- `caspian stats` is gone: `caspian status` and `caspian status <name>` show what it showed.
- `caspian create` does not start the instance, and `caspian restart` leaves it running in the background. An instance that `caspian shell` or `ssh` started stops with its last connection: run `caspian start <name>` for work that must go on without one.
- The base image is `caspian/1/ubuntu:26.04` and holds only what Caspian needs: Ubuntu with SSH, `sudo` and the `dev` user. Keep the entry `developer-basic` (`module.developer.basic`) for git, Vim and the other everyday tools, and install Python or a compiler in the Dockerfile. Every org's base is built again once.
- `caspian-install` is gone. In a Dockerfile, replace its line with `ARG CASPIAN_TOOLS` and `RUN caspian-guest tools install`.
- Claude Code starts in its own default permission mode, no longer in `bypassPermissions`.
- Every HTTP service needs `http.allow`: without it, the service's token is not used. The built-in modules write theirs; add it to your own services before you update.
- Authenticated Git LFS is off by default in `module.gitlab.api`, because the server can hand the VM a credential that works outside Caspian. `with: {lfs: true}` turns it on.
- An org's secrets come only from the folders that its `secrets.include` names, and secrets files are YAML.
- `caspian setup` proposes the machine's memory minus 4 GB for `limits.memory`.
- An instance that needs more memory than it has now swaps first, and takes memory back by itself only when its swap is full. The swap takes space on the host's disk while a guest swaps, up to the instance's `memory` less its `memory_min`.
- An error that names the command that fixes it prints the command on its own `help:` line. `config show` and `config check` name the command that stores a missing secret, and `secret ls` lists the missing ones.
- The boot hooks of an image have less than a minute together.
- A new guest kernel, which this release installs. Restart your running instances after the update, so that they boot it and Caspian can balance their memory.

### Fixed

- An instance that filled its memory answered nothing for minutes, with no shell and no new connection. With the new kernel, the VM gets memory back as soon as it cannot keep its pages in use, and a VM that has all its memory has its largest program killed within seconds.
- About one connection in 1800 from the guest to the host was interrupted: a boot that hung for two minutes, or a connection of the VM that failed for no reason. The guest now tries again.
- Git in the VM found no credential for a repository whose URL writes port 443, such as `https://gitlab.com:443/group/project.git`.
- An instance that lost its services kept their Git credentials and variables in the VM. The guest now writes them at every boot.

### Security

- A service's token is read only after its `http.allow` and `http.block` rules accept the request. `module.gitlab.api` excludes the requests that create or read credentials, reads of trigger tokens included.
- A response that echoes a service's token reaches the VM with the token replaced, in headers, trailers and streamed bodies, and the log records it without the token.
- Caspian is built with Go 1.27.5 and `golang.org/x/net` 0.64.0, which fix five advisories that its code reached: GO-2026-7052, GO-2026-7051, GO-2026-7049, GO-2026-7038 and GO-2026-7037.
- A secret written in a configuration file is refused by its name, and no message shows its value.

## 0.1.0 (2026-11-26)

### Added

- The first release of Caspian, with everything built in phase 1: AI coding agents run in Cloud Hypervisor micro-VMs on a Linux machine with KVM, with root inside the VM and nothing of the host but the folders you share. Caspian itself never needs root.
- Installing and updating: `caspian setup` prepares the machine, checking KVM and virtiofsd and installing shell completion for bash, zsh and fish; `caspian self-update` installs a release only after checking its signature and every checksum; `caspian doctor` checks the machine, `caspian cleanup` removes old components and unused images, and `caspian setup --remove` removes everything.
- Projects as setup repositories: `caspian init` writes a commented `caspian.toml`, an `image/Dockerfile` and an `AGENTS.md`. Settings merge from Caspian's defaults, the machine's `host.toml`, the org and the project, and `caspian config show` prints the result with the file each value comes from.
- Orgs keep their configuration, secrets, images and caches apart: `caspian org add`, `ls`, `base` and `rm`, and `caspian project rm` to remove a project.
- Instances: `caspian create`, `up`, `down`, `restart`, `rm` and `recreate`, with one name everywhere (`org.project.name`, or any shorter name that means one instance). An instance can have its own size or token in `instances/<name>.toml`. `/work` and the home are kept across `recreate`; disks grow when their size is raised and give freed space back to the host.
- Images: the project's Dockerfile is built in a builder VM with Buildah, from `caspian/base`, which each org builds on its own machine from Ubuntu 26.04 and can change (`caspian org base`). `caspian image build`, `ls` and `rm`, a build cache per org, and `caspian-install` for Claude Code, Codex, OpenCode and pi.
- Access: `caspian shell` (a login shell in `/work`, or one command), SSH by name (`ssh <project>.main.caspian`) without an SSH port, ports under `[ports]` forwarded to `127.0.0.1`, and `caspian fs` to list, copy, show and mount an instance's files.
- Shared folders: `mounts` share host folders over virtiofs, with the `$state` and `$cache` variables; Caspian's own folders and the setup repository itself are refused.
- Tokens stay on your machine: `caspian secret set`, `ls` and `rm` keep them in the org's secrets folder, the VM gets placeholders, and each service's proxy puts the real token in place of its placeholder on the way out to the service's hosts. Shipped services: `caspian:anthropic.api`, `caspian:anthropic.subscription` and `caspian:gitlab.api` (glab, and Git over HTTPS).
- The network: an allow list decides every connection by name or address (Ubuntu's archives, PyPI, npm and VS Code's hosts by default), UDP other than DNS is refused, and every decision is logged: `caspian net log`, and `--suggest` for the `allow` lines that would allow what was blocked. `[hosts]` gives names to machines on your network.
- Agents get an `AGENTS.md` that describes the sandbox and the project, which Claude Code, Codex, OpenCode and pi read, the VM's configuration in `/etc/caspian/config.toml`, and boot hooks in `/etc/caspian/boot.d/`.
- Watching instances: `caspian ps` (every org, project and instance, or one instance's card), `caspian stats` (CPU, memory, disk and network) and `caspian logs`.
- Limits: `[limits]` in `host.toml` caps the CPUs and memory all VMs use together, and builds have their own `[build]` resources.
