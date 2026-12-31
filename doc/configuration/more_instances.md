[Home](../../README.md) > [Configuration](../configuration.md) > Run more than one instance

# Run more than one instance

A project can have several VMs, side by side. Use a second one to let two agents work at the same time, to review in a clean system, or to push with your own token from a VM where no agent runs.

1. Declare it in `caspian.yaml`, with what differs from `main`:

   ```yaml
   instances:
     review:
       resources:
         memory: 2GB
   ```

   Without a difference, it is `review: {}`.

2. Create it, and open a shell in it:

   ```sh
   caspian create review
   caspian shell review
   ```

Both have the same image and configuration. Each has its own `/work` and home directory, so clone your repositories there too.

Name the instance you want to work with: `caspian shell main`, `caspian stop review`.

## 1. An instance with another token

The agent works in `main` with one token, and you push from `owner` with your own:

```yaml
services:
  gitlab: {from: module.gitlab.api}
instances:
  owner:
    services:
      gitlab:
        with: {secret: gitlab_owner_token}
```

```sh
caspian secret set personal gitlab_owner_token
caspian create owner
```

> [!WARNING]
> Run no agent in an instance with your own token. The agent could do there what you can do.

## 2. Good to know

- **What can differ:** `resources`, `services`, `mounts`, `user`, `system` and `agents`. The image is the same for all.
- **Only you need it?** Declare it in `caspian.local.yaml`, which your team does not get.
- **The VMs share the memory.** See [Memory and disks](../understand/memory_and_disk.md).
- **A shared folder is the same in both.** Two agents in one folder can overwrite each other's files.
- **To remove one,** run `caspian rm review`, then delete its lines.

> [!CAUTION]
> `caspian rm` deletes the instance's `/work`. Push or copy your work first.
