[Home](../../README.md) > [Configuration](../configuration.md) > Share a folder with the VM

# Share a folder with the VM

Use a shared folder for files that you and the agent both work with, such as documents, notes and local builds. For a single file, [copy it](#3-copy-single-files) instead.

1. Make a folder in the setup repository, on the host. Caspian does not make it for you, so that a typing mistake does not become a folder:

   ```sh
   mkdir shared
   ```

2. Name it in `caspian.yaml`, as `<folder on the host>:<folder in the VM>`:

   ```yaml
   mounts:
     folders: ["./shared:/work/shared"]
   ```

3. Apply it:

   ```sh
   caspian restart main
   ```

The folder is now `/work/shared` in the VM. It stays when you remove the instance, and all instances of the project see the same files.

> [!NOTE]
> Keep the code in `/work`, not in the shared folder. There, work with many small files has 5 to 30 % of the speed of your disk.

## 1. What it opens

> [!WARNING]
> The agent can write any file in the folder. Never run a script from it on the host, and read the agent's changes with `git diff` before you commit them.

- **The agent sees only this folder,** and the folders in it.
- **Some folders cannot be shared,** because Caspian or Git trusts what is in them: the whole setup repository, its `caspian/` and `.git` folders, and Caspian's own folders, such as `~/.caspian`.
- **A folder outside the setup repository works too,** such as `~/data:/data`. Your team may not have it, so write it in `caspian.local.yaml`.

## 2. A good use of `shared/`

| Folder | For | In Git |
|---|---|---|
| `shared/ai/skills/` | Skills that all agents of the project use | Yes |
| `shared/ai/workitem/` | The agent's notes on a task | No |
| `shared/releases/` | Builds that the agent hands to you | No |
| `shared/scripts/` | Scripts for the VM, such as one that clones the repositories | Yes |

Name the skills in the project's [`AGENTS.md`](agent_instructions.md), because no agent looks there without being told.

## 3. Copy single files

These work without a shared folder, on the host:

| I want to … | Command |
|---|---|
| Copy a file out of the VM | `caspian fs cp main:/work/report.pdf .` |
| Copy a folder into it | `caspian fs cp ~/my-code main:/work/` |
| Look at a file | `caspian fs cat main:/work/notes.md` |
| Open the VM's folder on the host | `caspian fs mount main:/work`, and `caspian fs umount main:/work` at the end |

`fs mount` needs `sshfs` on the host, and keeps the instance running while the folder is mounted.
