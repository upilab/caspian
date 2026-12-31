[Home](../../README.md) > [Configuration](../configuration.md) > Install tools and packages

# Install tools and packages

What the agent installs in the VM is gone after `caspian recreate`, except in `/work` and your home directory. Use this page for what every VM of the project must have.

## 1. AI tools

1. Add a tool's module to `caspian.yaml`:

   ```yaml
   services:
     claude-code: {from: module.tools.claude-code}
     codex: {from: module.tools.codex}
   ```

   | Tool | Module |
   |---|---|
   | Claude Code | `module.tools.claude-code` |
   | Codex | `module.tools.codex` |
   | OpenCode | `module.tools.opencode` |
   | pi | `module.tools.pi` |
   | agy (Antigravity) | `module.tools.agy` |
   | Git, Vim, nano, curl and other everyday tools | `module.developer.basic`, which a new project has |

2. Raise the version of the image, in the same file:

   ```yaml
   project:
     image: "hello:2"
   ```

3. Build the image, and move the instance to it:

   ```sh
   caspian recreate main
   ```

   It asks you to type the instance's name, because it replaces the system. `/work` and your home directory stay.

A tool comes without a login. For Claude Code, [add the service](anthropic.md). For another provider, [describe the service yourself](your_own_service.md).

> [!TIP]
> To try a tool without a new image, restart the instance after step 1 and run `caspian-guest tools install` in the VM. It goes in your home directory.

The tools update themselves in the VM. To keep one version of Claude Code, name it:

```yaml
services:
  claude-code:
    from: module.tools.claude-code
    tools:
      claude-code: {version: "2.1.332"}
```

## 2. Packages

Add Ubuntu's packages to the end of `caspian/image/Containerfile`. The file has the lines as comments:

```containerfile
USER root
RUN apt-get update && apt-get install -y --no-install-recommends \
    python3 python3-venv build-essential \
 && rm -rf /var/lib/apt/lists/*
USER dev
```

Then raise the version of the image and run `caspian recreate main`, as above.

- **A new VM has no Python, Node.js or compiler.** Add what your project needs.
- **Keep only the Containerfile and the files that it copies in `caspian/image/`.** Every build reads the whole folder.

### 2.1 Network access during a build

A separate VM builds the image. It can reach the public internet by default. It does not get your runtime service credentials. To restrict access, set `build.services.internet` to `false`. List the destinations the build needs under `build.services.<name>.network.allow`.

### 2.2 Refresh packages in the same version

> [!CAUTION]
> Forcing a rebuild of an existing image recreates **every instance that uses it**. This ends all running programs and discards each instance's system changes. Only `/work` and your home directory on the VM's disks survive. Back up important data first.

On the host:

```sh
caspian image build --force --no-cache
```

## 3. A service at every start

The VM has no systemd, so a database from `apt` does not start by itself. Start it with a script:

1. Write `caspian/image/boot.d/50-postgresql`:

   ```sh
   #!/bin/sh
   service postgresql start
   ```

2. Copy it in the Containerfile, after the packages:

   ```containerfile
   COPY --chmod=755 boot.d/ /etc/caspian/boot.d/
   ```

3. Raise the version of the image and run `caspian recreate main`.

Before login, Caspian runs executable regular files in alphabetical order as root. Each script has 30 seconds. On timeout, Caspian stops the script and its process group. It logs failures and timeouts and continues booting. Check `caspian logs main` on the host.

The whole boot has a separate 60-second deadline. Start long tasks in the background.
