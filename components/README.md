# Components

The parts of a Caspian release besides its binaries, one folder each:

| Folder | Builds | Pinned in `components.toml` |
|---|---|---|
| `kernel/` | `vmlinux`, the guest kernel | yes |
| `initramfs/` | `initramfs.cpio.gz`: `caspian-init` as `/init`, with a static `mke2fs` | no: every release builds it |
| `cloud-hypervisor/` | `cloud-hypervisor`, the upstream static build | yes |
| `builder/` | `builder.ext4`, the disk the builder VM boots from | yes |

Each folder holds everything that builds its component: `build.sh`, and the upstream versions and checksums it uses, in `source.sh` (the builder's base is its Containerfile's `FROM`).

```sh
components/<name>/build.sh <work folder> <output folder>   # the initramfs also takes the Caspian version
components/<name>/build.sh --version                       # the upstream version (not for the initramfs)
```

The work folder keeps downloads and sources between builds. `scripts/release.py --rebuild <name>` runs the script, publishes the result and pins it. A release refuses to go out when a pinned component's folder changed since its build: `components.toml` has a hash of the folder's files.
