[Home](../../README.md) > [Configuration](../configuration.md) > Configuration examples

# Configuration examples

Copy the example that is closest to your project, and change it. The first one is a whole `caspian.yaml`. The others show what you add to the file that `caspian init` writes.

After a change, run `caspian config check`. It names each secret that is missing.

## 1. Claude Code on GitLab

The agent uses your Claude subscription, and works on repositories on gitlab.com:

```yaml
project:
  org: personal
  name: hello
  image: "hello:1"
  containerfile: ./caspian/image/Containerfile

resources:
  cpu: 4
  memory: 8GB

agents:
  instructions: [./caspian/AGENTS.md]

services:
  developer-basic: {from: module.developer.basic}     # Git, curl and other everyday tools
  claude-code: {from: module.tools.claude-code}       # the agent
  anthropic: {from: module.anthropic.subscription}    # access to Claude
  gitlab: {from: module.gitlab.api}                   # Git and the API of GitLab
```

```sh
caspian secret set personal anthropic_subscription_token
caspian secret set personal gitlab_token
caspian create
```

[Use Claude](anthropic.md) and [Use GitLab](gitlab.md) show how to make the two tokens.

## 2. A web application with a database

The VM has Node.js and PostgreSQL, and you see the application in your browser. In `caspian.yaml`:

```yaml
services:
  web:
    network:
      ports:
        3000: auto
```

At the end of `caspian/image/Containerfile`:

```containerfile
USER root
RUN apt-get update && apt-get install -y --no-install-recommends \
    nodejs npm postgresql \
 && rm -rf /var/lib/apt/lists/*
COPY --chmod=755 boot.d/ /etc/caspian/boot.d/
USER dev
```

In `caspian/image/boot.d/50-postgresql`, which starts the database with the VM:

```sh
#!/bin/sh
service postgresql start
```

> [!CAUTION]
> Starting PostgreSQL at boot does not preserve its database across recreation. Back up important databases or arrange persistent storage before recreating the instance or forcing an image rebuild.

Run `caspian start main` on the host. It prints the address for your browser. In the VM, start your application on port `3000`, then open the address on the host.

[Install tools and packages](tools.md) and [Open a port of the VM](ports.md) explain the parts.

## 3. Your company's network

The agent uses the GitLab server of your company, a package registry, and one machine in the lab:

```yaml
services:
  gitlab: {from: module.gitlab.api, with: {host: gitlab.example.com}}
  registry:
    network:
      allow: ["packages.example.com"]
  lab:
    network:
      hosts:
        testbox: 192.168.1.50
      allow: ["tcp://testbox:22"]
```

[Reach machines on your network by name](local_machines.md) explains `hosts`.

## 4. A model on your own server

The agent uses a model that runs on a machine in your network, over plain HTTP and without a token:

```yaml
services:
  opencode: {from: module.tools.opencode}
  model:
    network:
      hosts:
        llm: 192.168.1.60
      allow: ["tcp://llm:11434"]
```

In the agent's own settings, the server is `http://llm:11434`.

## 5. A service with a token

The agent reads tickets, cannot change them, and never sees the token:

```yaml
services:
  tickets:
    http:
      hosts: [tickets.example.org]
      token: $secret.tickets_token
      allow: ["GET /api/tickets/**"]
    network:
      allow: [tickets.example.org]
    env:
      TICKETS_TOKEN: $secret.tickets_token.placeholder
```

```sh
caspian secret set personal tickets_token
```

[Use a service of your own](your_own_service.md) explains each line.

## 6. Two agents side by side

One agent writes the code in `main`. Another one reviews it in `review`, with less memory and a token that can only read:

```yaml
services:
  gitlab: {from: module.gitlab.api}
instances:
  review:
    resources:
      memory: 2GB
    services:
      gitlab:
        with: {secret: gitlab_read_token}
```

```sh
caspian secret set personal gitlab_read_token
caspian create review
```

## 7. Nothing but Claude

The VM reaches only Claude's API and the servers that Claude Code uses for installation and updates. This turns off the package servers that every VM reaches otherwise:

```yaml
services:
  ubuntu: false
  pypi: false
  npm: false
  vscode: false
  claude-code: {from: module.tools.claude-code}
  anthropic: {from: module.anthropic.subscription}
```

Bring your code with `caspian fs cp` or a [shared folder](shared_folder.md).

## 8. Settings outside `caspian.yaml`

**Only you, in one project.** `caspian.local.yaml` is beside `caspian.yaml`, and Git ignores it. A stronger VM, a folder of yours, and always the same port:

```yaml
resources:
  cpu: 8
  memory: 16GB
mounts:
  folders: ["~/data:/data"]
instances:
  main:
    services:
      web:
        network:
          ports:
            3000: 3000
```

**All projects in an org.** `~/.caspian/orgs/acme/org.yaml`:

<!-- caspian-test: org.yaml -->
```yaml
services:
  gitlab: {from: module.gitlab.api, with: {host: gitlab.example.com}}
  anthropic: {from: module.anthropic.api}
user:
  email: jane@acme.example
```

**Your machine.** Set storage paths before creating instances. Changing a path [does not move the files](files.md). In `~/.caspian/host.yaml`:

```yaml
limits:
  memory: 24GB            # for all VMs together
user:
  name: Jane Doe
  email: jane@example.com
paths:
  state: /data/caspian    # the disks and images, on another drive
```

[Which file sets what](configuration_files.md) explains which file wins.
