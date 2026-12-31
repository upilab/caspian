[Home](../../README.md) > [Configuration](../configuration.md) > Configuration keys

# Configuration keys

Every key of Caspian's YAML files. [Which file sets what](configuration_files.md) says where to write one. `caspian config show main` shows the configuration for the next start. Inside the VM, `/etc/caspian/config.yaml` shows what it received at its last start.

A key is written here as a path: `resources.memory` is the key `memory` under `resources`. `<name>` is a name that you choose.

## 1. What applies a change

| You changed | What applies it |
|---|---|
| Network rules, services, mounts, ports, ordinary resource settings, agent instructions, Git author or time zone | `caspian restart main` |
| Containerfile, build context, image tools or their options | Raise the version in `project.image`, then run `caspian recreate main` |
| Selected an existing version in `project.image` | `caspian recreate main` |
| Reduced `resources.system_disk` | `caspian recreate main` |
| Reduced `resources.disk` | You cannot shrink this disk |
| Token value | The next request uses it without a restart |
| Token placeholder | `caspian restart main` |
| `build` settings | The next image build |
| `limits.memory` | The next time Caspian balances memory |
| Added an instance | `caspian create <name>` |
| `project.name` or `project.org` | This does not rename existing instances. Choose the [org](separate_orgs.md) and project name before creating them |
| `paths.state`, `paths.cache` or `paths.run` | Caspian looks in the new [folders](files.md) but does not move files |

## 2. `project`

| Key | Means | Default |
|---|---|---|
| `project.org` | The org that the project belongs to. Only in `caspian.yaml`, which must have it | – |
| `project.name` | The project's name: small letters, digits, `-` and `_` | – |
| `project.image` | The image's name and version, such as `"hello:1"`. A new version is a new image | – |
| `project.containerfile` | The file that builds the image | – |
| `project.other_orgs` | Other orgs whose files this project may name, as `org.<name>:<path>` | None |

## 3. `resources`

The size of the VM. A size is a number with `MB`, `GB` or `TB`.

| Key | Means | Default |
|---|---|---|
| `resources.cpu` | The number of CPUs that the VM sees | 2 |
| `resources.memory` | The most memory that it gets | 4GB |
| `resources.memory_min` | The least that it runs with | 1GB, or `memory` when that is less |
| `resources.disk` | The disk for `/work` and your home directory. It never gets smaller | 40GB |
| `resources.system_disk` | The disk for the rest of the system | 20GB |

## 4. `services`

The entries: everything that the VM may use. An entry needs at least one of these keys. `services.<name>: false` turns off an entry that an earlier file defined.

| Key | Means | Default |
|---|---|---|
| `services.<name>.from` | The [module](modules.md) that fills the entry, such as `module.gitlab.api` | None |
| `services.<name>.with` | The module's options | The module's |
| `services.<name>.network.allow` | The [destinations](allow_a_destination.md) that the VM may reach | None |
| `services.<name>.network.hosts` | [Names for machines](local_machines.md) on your network, each with its IPv4 address | None |
| `services.<name>.network.ports` | [Ports of the VM](ports.md) that the host can open: `8000: auto`, or a fixed port in an instance's section | None |
| `services.<name>.env` | Variables in the VM. `$secret.<name>.placeholder` is a token's placeholder | None |
| `services.<name>.tools` | Tools to install: `true`, or the tool's options | None |
| `services.<name>.tools.<name>.version` | The version to install, in quotes. Only `claude-code` can | The latest |

### 4.1 A service with a token

| Key | Means | Default |
|---|---|---|
| `services.<name>.http.hosts` | The servers that get the token, with a port when it is not 443 | Required |
| `services.<name>.http.token` | The secret with the token, as `$secret.<name>` | Required |
| `services.<name>.http.headers` | The headers in which Caspian replaces the placeholder | `[Authorization]` |
| `services.<name>.http.allow` | The [requests](your_own_service.md#3-write-the-rules) that may carry the token, as `METHOD /path` | Required |
| `services.<name>.http.block` | Requests that may not, although `allow` has them | None |
| `services.<name>.git.placeholder` | What Git sends as the password, as `$secret.<name>.placeholder` | None |
| `services.<name>.git.username` | What Git sends as the user | `oauth2` |
| `services.<name>.git.user.name` | The author's name in the repositories of this server | `user.name` |
| `services.<name>.git.user.email` | Their email | `user.email` |

An entry with `git` needs `http` too.

## 5. `mounts`

| Key | Means | Default |
|---|---|---|
| `mounts.folders` | [Shared folders](shared_folder.md), as `<folder on the host>:<folder in the VM>` | None |

The folder on the host can start with `./`, which is the folder of the file that you write it in, with `~/`, or with one of these:

| Start | Is | Use it for |
|---|---|---|
| `$cache` | Caspian's cache folder of the org | Downloads that all projects of the org share |
| `$project_cache` | The same, for this project | Its own cache |

Caspian refuses to share its state directory or any folder inside it, including `$state` and `$project_state`. For persistent data, share a folder outside Caspian's state.

## 6. `agents`

| Key | Means | Default |
|---|---|---|
| `agents.instructions` | The [files](agent_instructions.md) that Caspian joins into the VM's `/work/AGENTS.md`, after its own text | None |

## 7. `user` and `system`

| Key | Means | Default |
|---|---|---|
| `user.name` | The [author](commit_author.md) of Git's commits | From `caspian setup` |
| `user.email` | The author's email | From `caspian setup` |
| `system.timezone` | The VM's time zone, such as `Europe/Lisbon` | The host's |

## 8. `instances`

| Key | Means | Default |
|---|---|---|
| `instances.<name>` | An [instance](more_instances.md) and what differs in it. It takes `resources`, `services`, `mounts`, `agents`, `user`, `system`, `secrets`, `modules` and `project.other_orgs`, with the keys of this page | `main` exists always |

## 9. `build`

A separate VM builds images. It has its own network rules and no runtime service credentials. To restrict public internet access, set `build.services.internet` to `false` and list the destinations you need under `build.services.<name>.network.allow`.

| Key | Means | Default |
|---|---|---|
| `build.resources.cpu` | Its CPUs | 4 |
| `build.resources.memory` | The most memory that it gets | 4GB |
| `build.resources.memory_min` | The least that it runs with | 1GB |
| `build.services.<name>.network.allow` | The destinations that a build may reach | The entry `internet` with `"*"` |

## 10. Other files

| Key | Means | Default |
|---|---|---|
| `include` | Configuration files to read before this one: `./<path>`, or `org:<path>` in the org's folder | None |
| `secrets.include` | The folders with the stored tokens | `./secrets` in `org.yaml` |
| `modules.include` | The folders with your own modules | `./modules` in `org.yaml` |

## 11. Only in `~/.caspian/host.yaml`

Choose paths before creating instances. See [storage defaults and migration](files.md) for the XDG variables that override these defaults.

| Key | Means | Default |
|---|---|---|
| `limits.memory` | The memory for all VMs together. No VM starts without it | From `caspian setup` |
| `limits.cpu` | Has no effect yet | – |
| `paths.state` | The folder for instances and images | `~/.local/state/caspian` |
| `paths.cache` | The folder for build caches | `~/.cache/caspian` |
| `paths.run` | The folder for what runs now | `/run/user/<your number>/caspian` |

`user` can be in this file too.

## 12. Only in a secrets file

`caspian secret set` writes these files.

| Key | Means | Default |
|---|---|---|
| `secrets.<name>.value` | The token | Required |
| `secrets.<name>.placeholder` | What the VM sees instead | One that Caspian makes from the name |

## 13. Only in a modules file

[Write your own module](modules.md#4-write-your-own-module) has an example.

| Key | Means | Default |
|---|---|---|
| `modules.<name>.description` | What the module brings, in one sentence | None |
| `modules.<name>.params.<name>.type` | An option's type: `string`, `integer`, `boolean` or `list` | Required |
| `modules.<name>.params.<name>.default` | Its value when nobody sets it. Without one, the option is required | None |
| `modules.<name>.params.<name>.description` | What the option does | None |
| `modules.<name>.config` | The entry, with `{{.<option>}}` where an option's value goes | Required |
| `modules.<name>.when.<name>` | More of the entry, when this `boolean` option is `true` | None |

## 14. Lists

A list adds to the lists of the earlier files. Two more keys exist for most lists:

| Key | Does |
|---|---|
| `<list>_remove` | Takes these items out: `allow_remove: [files.pythonhosted.org]` |
| `<list>_clear` | `true` empties the list first |

## 15. The YAML that Caspian reads

- **Quotes** around a value that starts with `*`, and around a version such as `"2.10"`.
- **Spaces** for the indentation, no tabs.
- **Each key once** in a section.
- **No anchors, aliases or tags** (`&`, `*name`, `!`).
