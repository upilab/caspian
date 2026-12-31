[Home](../README.md) > Caspian CLI

# Caspian CLI

Run `caspian` on the host. `caspian <command> --help` prints the same as this page, for your version.

**Contents:**

- [1. For every day](#1-for-every-day)
- [2. Names](#2-names)
- [3. All commands](#3-all-commands)
  - [3.1 Instances](#31-instances)
  - [3.2 Files](#32-files)
  - [3.3 Network](#33-network)
  - [3.4 Images](#34-images)
  - [3.5 Orgs, projects and secrets](#35-orgs-projects-and-secrets)
  - [3.6 Configuration](#36-configuration)
  - [3.7 Caspian itself](#37-caspian-itself)
  - [3.8 Options of every command](#38-options-of-every-command)
  - [3.9 In the VM](#39-in-the-vm)

## 1. For every day

| I want to … | Command |
|---|---|
| Work in the VM | `caspian shell` |
| See what runs, and how much memory it uses | `caspian status` |
| [Keep the VM running after disconnecting](understand/instances.md#2-keep-an-instance-running) | `caspian start` |
| Stop the VM without deleting its files | `caspian stop` |
| Apply [most configuration changes](configuration/keys.md#1-what-applies-a-change) | `caspian restart main` |
| See why a connection was blocked | `caspian net log main` |
| Copy a file out of the VM, or into it | `caspian fs cp main:/work/report.pdf .` |
| Replace a token | `caspian secret set personal gitlab_token` |
| Get a fresh system, and keep `/work` and your home directory | `caspian recreate main` |
| Free disk space | `caspian cleanup` |

[Instance lifecycle](understand/instances.md) explains when a VM stops, and what is kept.

> [!CAUTION]
> `caspian rm main` deletes the instance with its `/work`. Push or copy your work first.

## 2. Names

An instance has a full name, such as `personal.hello.main`: the org, the project and the instance. Use the shortest part that is clear:

| Where you are | Write |
|---|---|
| In the project's folder, with one instance | Nothing: `caspian shell` |
| In the project's folder, with several | `caspian shell main` |
| Anywhere else | `caspian shell hello.main` |

When a name fits several instances, Caspian lists them. The Tab key completes commands and names.

With the line in `~/.ssh/config` that `caspian setup` offers, `ssh hello.main.caspian` works too, as does every program that uses SSH.

## 3. All commands

- **`[name]`** usually means an instance. In a project with one instance, you can usually leave it out. See the exceptions for `status` and [`config show`](#36-configuration).
- **"Changes"** says what a command touches. "Nothing" means no change to the instance or configuration. Starting a VM runs boot scripts and activates services and forwarded ports.
- **Ctrl-C** stops every command.

### 3.1 Instances

| Command | Does | Options | Changes |
|---|---|---|---|
| `caspian create [name]` | Creates an instance, and builds the image when it is missing. Starts nothing | `--create-mount-folders`: make the missing shared folders on the host | A new instance |
| `caspian start [name]` | Starts an instance in the background, or puts a running one there | `--create-mount-folders` | The instance |
| `caspian stop [name]` | Takes it out of the background. It stops at once, or when its last connection closes | `--now`: close the connections and stop at once | Ends its programs |
| `caspian restart [name]` | Stops and starts it in the background, with the current configuration | `--now`: close the open connections, `--create-mount-folders` | Ends its programs |
| `caspian recreate [name]` | Gives it a new system from the image that `caspian.yaml` names. Asks for the name | `--force`: do not ask, `--create-mount-folders` | Deletes everything outside `/work` and your home directory |
| `caspian rm <name>` | Removes it with its disks. Asks for the name | `--force`: do not ask | **Deletes `/work` and your home directory** |
| `caspian shell [name] [-- command]` | Opens a shell in `/work`, or runs one command. | | Starts a stopped instance. Commands in the VM can change its contents |
| `caspian status [name]` | Shows orgs, projects and instances as a tree. Accepts an org, project or instance name. Uses the flat view when piped or when terminal colors are off | `--flat`: one line for each instance | Nothing |
| `caspian logs [name]` | Prints the logs of the VM, the hypervisor and the services | `--lines`: how many lines of each, 40 without it | Nothing |

### 3.2 Files

`<name>:<path>` is a path in an instance, such as `main:/work`. These commands start a stopped instance.

| Command | Does | Changes |
|---|---|---|
| `caspian fs ls <name>:<path>` | Lists a folder | Starts the instance if stopped |
| `caspian fs cat <name>:<path>` | Prints a file | Starts the instance if stopped |
| `caspian fs cp <src> <dst>` | Copies files and folders into an instance, out of it, or between two | The target |
| `caspian fs mount [<name>:<path> [folder]]` | Shows a folder of the VM as a folder on the host. Without arguments, lists the mounts. Needs `sshfs` | A folder on the host |
| `caspian fs umount <name>:<path>` | Ends that | A folder on the host |

### 3.3 Network

| Command | Does | Options | Changes |
|---|---|---|---|
| `caspian net log [name]` | Shows [recorded connections](troubleshooting.md#3-a-connection-or-a-login-fails) and decisions | `--follow`: keep showing new ones, `--suggest`: suggest rules for eligible blocked destinations | Nothing |

### 3.4 Images

| Command | Does | Options | Changes |
|---|---|---|---|
| `caspian image build [project]` | Builds the version that `caspian.yaml` names | `--force`: build an existing version again, and move its instances to it, `--no-cache`: with fresh packages | With `--force`, everything outside `/work` and your home directory in these instances |
| `caspian image ls` | Lists the images | | Nothing |
| `caspian image rm <image>` | Deletes an image that no instance uses, such as `personal/hello:1` | | The image |

### 3.5 Orgs, projects and secrets

| Command | Does | Options | Changes |
|---|---|---|---|
| `caspian org ls` | Lists the orgs | | Nothing |
| `caspian org add <name>` | Makes an org with its folder in `~/.caspian/orgs/` | | A new org |
| `caspian org base <name>` | Writes the base image's Containerfile into the org's folder, so that you can change it | | A new file |
| `caspian org rm <name>` | Removes an org. Asks for the name | `--force`: do not ask | **Deletes its instances**, images, settings and tokens |
| `caspian project rm <name>` | Removes a project's instances. The setup repository stays. Asks for the name | `--force`: stop its instances and do not ask | **Deletes its instances** with their `/work` |
| `caspian secret ls [org]` | In a project, lists available secrets and whether its instances use them (`USED`). With an org name, lists secrets stored there without usage. Neither shows values | | Nothing |
| `caspian secret set <org> <name>` | Asks for a token and stores it. Running instances use it at once | `--placeholder`: what the VM sees instead | Every project and instance that uses this secret |
| `caspian secret rm <org> <name>` | Removes a stored token | | The secret |

### 3.6 Configuration

`config show` uses a local instance name in the selected setup repository, not a qualified name. Omitting it does not select the only instance.

| To see | Run on the host |
|---|---|
| Project settings without instance overrides | `caspian config show` |
| Settings for `main` at its next start | `caspian config show main` |
| Settings for `main` in another setup repository | `caspian -C ~/projects/hello config show main` |

Inside a running VM, `/etc/caspian/config.yaml` shows what it received at its last start. Replacing a token value needs no restart. See [What applies a change](configuration/keys.md#1-what-applies-a-change).

| Command | Does | Options | Changes |
|---|---|---|---|
| `caspian init` | Writes `caspian.yaml`, a Containerfile and an `AGENTS.md` into this folder | | New files |
| `caspian config show [name]` | Prints the whole configuration, and the file of each value | `--raw`: each entry's parts, before the modules fill it | Nothing |
| `caspian config check` | Checks every file, and that the tokens are stored | | Nothing |
| `caspian config defaults` | Prints the built-in defaults and modules | | Nothing |
| `caspian doctor` | Checks your machine and Caspian's own files | | Nothing |

### 3.7 Caspian itself

If you declined SSH names during setup, add `Include ~/.caspian/ssh/config` at the top of `~/.ssh/config`. Setup does not ask again.

| Command | Does | Options | Changes |
|---|---|---|---|
| `caspian setup` | Installs Caspian and prepares your machine. The `setup` of another version updates to that version. Run it again to supply missing settings. Change existing memory and Git author settings in `~/.caspian/host.yaml` | `--memory`: the memory for all VMs together, `--name` and `--email`: the author of your commits, `--remove`: remove Caspian, `--force`: with `--remove`, do not ask | Caspian's files. **`--remove` deletes all instances** |
| `caspian self-update` | Installs the latest release, never an older one than yours, then cleans up | | Caspian's program and files |
| `caspian cleanup` | Removes old versions, and images that nobody uses. Instances stay | `--dry-run`: only list them | Unused files |

### 3.8 Options of every command

| Option | Means |
|---|---|
| `-C`, `--dir <folder>` | Run as if you were in this folder |
| `--org <org>` | Choose the org, when a name exists in several |
| `-v`, `--verbose` | Show more |
| `-h`, `--help` | Show the help |
| `--version` | Show the version of Caspian and its parts. Only without a command |

### 3.9 In the VM

`caspian-guest` manages the AI tools and the everyday tools. Without a tool's name, `install` and `update` take those of the configuration.

| Command | Does | Changes |
|---|---|---|
| `caspian-guest tools list` | Lists the tools that it can install | Nothing |
| `caspian-guest tools status` | Shows which are installed | Nothing |
| `caspian-guest tools install [tool...]` | Installs tools that are missing | The VM |
| `caspian-guest tools update [tool...]` | Installs their latest versions | The VM |
| `caspian-guest tools edit <tool>` | Copies a tool's install script to `~/.caspian-guest/tools/`. From then on, your copy runs | A file in your home directory |
| `caspian-guest tools diff <tool>` | Shows what you changed in your copy | Nothing |
| `caspian-guest tools reset <tool>` | Deletes your copy | A file in your home directory |
