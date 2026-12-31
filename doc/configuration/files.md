[Home](../../README.md) > [Configuration](../configuration.md) > Caspian's files

# Caspian's files

These are the default locations for Caspian's files on your machine.

| Place | Holds | Size |
|---|---|---|
| `~/.local/bin/caspian` | The program | 15 MB |
| `~/.caspian/` | Settings, orgs, tokens and Caspian's own parts | 350 MB |
| `~/.local/state/caspian/` | Images, and the disks of the instances | 1 to 2 GB for each project, plus your work |
| `~/.cache/caspian/` | What image builds can use again | A few GB for each org |
| `/run/user/<your number>/caspian/` | What runs now: logs and connections | Little, gone after a restart of your machine |

Absolute values of `XDG_STATE_HOME`, `XDG_CACHE_HOME` and `XDG_RUNTIME_DIR` set the parent folders for state, cache and runtime files. Caspian adds `caspian` to each. Without a valid runtime directory, Caspian uses a per-user folder under the temporary directory.

Choose `paths` in [`host.yaml`](keys.md#11-only-in-caspianhostyaml) before creating instances. Changing a path does not move files. Migration is manual. If images or instances disappear after changing `paths.state`, restore the old setting to find them again.

## 1. Your settings: `~/.caspian/`

| File or folder | Holds | Edit it? |
|---|---|---|
| `host.yaml` | The memory for all VMs, your name and email | Yes |
| `orgs/<org>/org.yaml` | Settings for all projects of the org | Yes |
| `orgs/<org>/AGENTS.md` | Instructions for all its agents | Yes |
| `orgs/<org>/modules/` | Modules of your own | Yes |
| `orgs/<org>/secrets/` | The tokens. Only you can read them | With `caspian secret set` |
| `orgs/<org>/base/` | The org's own base image, after `caspian org base` | Yes |
| `README.md`, `doc/` | These pages, for your version | No |
| `CONTRIBUTING.md`, `go.mod` | Two files that the README links to | No |
| `LICENSE`, `NOTICE`, `licenses/` | Caspian's license, and those of the work of others in it | No |
| `schema/` | What editors use to check your files | No |
| `components/` | The kernel and the other parts of the VMs | No |
| `ssh/` | Caspian's own SSH key and settings | No |
| `mounts/` | Folders that `caspian fs mount` shows | No |

> [!CAUTION]
> The tokens are plain text in files that only your user can read. Do not put `~/.caspian` in a synchronized folder, and encrypt the disk of a laptop.

## 2. A project: the setup repository

It is wherever you made it. `caspian init` writes these files, and no command removes them:

| File | Holds | In Git |
|---|---|---|
| `caspian.yaml` | The project's configuration | Yes |
| `caspian.<name>.yaml` | More of it, when you want several files | Yes |
| `caspian.local.yaml` | Your own changes | No |
| `caspian/image/Containerfile` | What is in the image | Yes |
| `caspian/AGENTS.md` | Instructions for the agents | Yes |
| `caspian/.caspian.schema.json` | What editors use to check your files. Caspian writes it again when needed | No |

## 3. Outside these folders

`caspian setup` adds these, and `caspian setup --remove` takes them out:

- A line in `~/.ssh/config`, when you accept it, so that `ssh hello.main.caspian` works.
- A few lines in `~/.bashrc` or `~/.zshrc`, when you accept them, so that your shell finds `caspian`.
- Files for the Tab key in the folders of bash, zsh and fish.

## 4. What removes what

| Command | Removes |
|---|---|
| `caspian recreate main` | The instance's system. `/work` and your home directory stay |
| `caspian rm main` | The instance with its disks |
| `caspian project rm hello` | All instances of the project. Its images and the setup repository stay |
| `caspian org rm acme` | The org: instances, images, settings and tokens |
| `caspian cleanup` | Old versions of Caspian's parts, and images that nobody uses |
| `caspian setup --remove` | Leaves setup repositories and custom storage folders whose last path component is not `caspian` |

## 5. In the VM

| Place | Holds | After `caspian recreate` |
|---|---|---|
| `/work` | Your code | Kept |
| `/home/dev` | The home of the user `dev` | Kept |
| `/work/AGENTS.md` | The agent's instructions. Written again at each start | Written again |
| `/etc/caspian/config.yaml` | The instance's configuration, to read | Written again |
| `/opt/caspian/share/` | These pages, without pictures | As in your version |
| Everything else | The system | New, from the image |
