[Home](../../README.md) > [Configuration](../configuration.md) > Give the VM more memory, CPUs or disk

# Give the VM more memory, CPUs or disk

Change the numbers in `caspian.yaml`, under the `resources:` that is there:

```yaml
resources:
  cpu: 4
  memory: 8GB
  disk: 80GB
```

Then:

```sh
caspian restart main
caspian status main
```

| Key | Is | Without it |
|---|---|---|
| `cpu` | The number of CPUs that the VM sees. VMs share the host's CPUs, so an idle VM costs nothing | 2 |
| `memory` | The most memory that the VM gets | 4GB |
| `memory_min` | The least that it runs with, when other VMs need memory | 1GB |
| `disk` | `/work` and your home directory | 40GB |
| `system_disk` | Everything else, which `caspian recreate` replaces | 20GB |

For yourself only, write the same lines in `caspian.local.yaml`.

## 1. Memory

All VMs together share the memory that `caspian setup` asked you for. It is in `~/.caspian/host.yaml`:

```yaml
limits:
  memory: 24GB
```

- **An instance may have all of it as its `memory`.** When a second one starts, the first lends it what it does not use.
- **Give an important instance a larger `memory_min`,** so that the others cannot take that much.
- **More `memory` than your machine has is accepted,** and ends badly. Stay under `limits.memory`.

See [Memory and disks](../understand/memory_and_disk.md) for the details.

## 2. Disk

- **A disk grows at the next start,** and keeps its files.
- **A disk never gets smaller.** A smaller number gives a warning. For `system_disk`, `caspian recreate` applies it.
- **Only what is written takes space** on your machine. `disk: 200GB` costs nothing at first.

## 3. Image builds

A build has a VM of its own, with 4 CPUs and 4 GB. When a build runs out of memory, such as while it compiles, give it more:

```yaml
build:
  resources:
    memory: 8GB
```
