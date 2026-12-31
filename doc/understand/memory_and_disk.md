[Home](../../README.md) > [Understand Caspian](../understand.md) > Memory and disks

# Memory and disks

Your VMs share the memory of your machine, and each has its own disks. You set the limits, and Caspian uses only what the VMs need.

## 1. How VMs share memory

All running VMs share the memory that you set with `limits.memory` in `~/.caspian/host.yaml`. When a VM starts, the others give up memory that they do not need. When it stops, they get it back.

In this example, `limits.memory` is 24 GB, and `main` may use all of it:

![main runs alone with 24 GB and uses 10. When review starts, main keeps 22 GB and review gets 2. When review stops, main has 24 GB again.](../images/memory.drawio.png)

Two settings control how much memory an instance gets:

| Key | Meaning | Default |
|---|---|---|
| `resources.memory` | The maximum | 4GB |
| `resources.memory_min` | The minimum. The instance starts only if this much is available | 1GB |

Caspian adjusts the memory when an instance starts or stops, and when a VM runs low. It never takes away memory that programs are using.

> [!NOTE]
> In the VM, `free` always shows `resources.memory` as the total, and counts memory that other VMs use as *used*. Look at *available* instead, or run `caspian status main` on your machine.

## 2. When memory runs out

- **An instance cannot start** if its `memory_min` is not available. The message lists the running VMs. Stop one of them, lower `memory_min`, or raise `limits.memory`.
- **A running VM uses swap** when it needs more memory than it can get. Swap is on your disk, so the VM becomes slow. Its size is `memory` minus `memory_min`: if both are the same, there is no swap.
- **Linux ends a program** in the VM when memory and swap are both full.

See [The VM is slow](../troubleshooting.md#4-the-vm-is-slow) to find the cause.

## 3. The disks of an instance

| Disk | Contains | Default size | After `caspian recreate` |
|---|---|---|---|
| Work disk | `/work` and your home directory | `resources.disk`: 40GB | Kept |
| System disk | Everything else | `resources.system_disk`: 20GB | Reset |

- The sizes are limits. A disk uses only as much space on your machine as it contains, and a new instance needs a few megabytes.
- When you delete files in the VM, your machine gets the space back at the next start, or within a day.
- To make a disk larger, raise its size and restart the instance. The work disk cannot become smaller. The system disk gets a smaller size with `caspian recreate`.

`caspian status main` shows how full the disks are.

## 4. Disk space on your machine

| What | Size | How to free it |
|---|---|---|
| Images | 0.4 to 1.5 GB for each version | `caspian cleanup` removes unused images |
| Build cache | A few GB for each org | Only `caspian org rm` removes it, together with the org |
| Caspian itself | About 350 MB | – |

To store disks and images on another drive, set `paths.state` before you create instances. [Caspian's files](../configuration/files.md) lists all locations.
