#!/usr/bin/env bash
# Builds the builder disk component: this folder's Containerfile, written to an
# ext4 disk with mke2fs -d. As root, such as in a container of Buildah's image,
# it uses Buildah; as an ordinary user, as for scripts/release.py, it uses
# rootless Podman, whose `podman unshare` keeps the files' owners without root.
# The disk is sized to its content: the builder mounts it read-only, so it needs
# no free space. It needs no work folder: its temporary files go to a folder of
# their own.
#
# Usage: components/builder/build.sh <work folder> <output folder>
#        components/builder/build.sh --version     prints the Containerfile's Ubuntu release
set -euo pipefail

here="$(dirname "$(realpath "$0")")"
if [[ "${1:-}" == "--version" ]]; then
    sed -n 's/^FROM .*ubuntu:\([0-9.]*\).*/\1/p' "$here/Containerfile"
    exit 0
fi
: "${1:?usage: build.sh <work folder> <output folder>}"
out="$(realpath -m "${2:?usage: build.sh <work folder> <output folder>}")"
mkdir -p "$out"
rm -f "$out/builder.ext4"

# write_disk <root folder> writes the disk from an unpacked root file system.
write_disk() {
    local size_mb=$(($(du -sm "$1" | cut -f1) * 12 / 10 + 64))
    mke2fs -q -t ext4 -d "$1" "$out/builder.ext4" "${size_mb}M"
    echo "builder disk: $out/builder.ext4 (${size_mb} MB)"
}

if [[ $EUID -eq 0 ]]; then
    buildah=(buildah --storage-driver vfs)
    "${buildah[@]}" build --quiet --isolation chroot -t caspian-builder "$here" >/dev/null
    container="$("${buildah[@]}" from caspian-builder)"
    write_disk "$("${buildah[@]}" mount "$container")"
    "${buildah[@]}" rm "$container" >/dev/null
    exit 0
fi

work="$(mktemp -d)"
trap 'podman unshare rm -rf "$work"' EXIT
# Without the layer cache and with a fresh base image: a new builder gets
# the day's Ubuntu packages, which is why it is built again.
podman build --quiet --no-cache --pull=always -t caspian-builder "$here" >/dev/null
container="$(podman create caspian-builder)"
podman export "$container" -o "$work/rootfs.tar"
podman rm --force "$container" >/dev/null
podman unshare bash -c "$(declare -f write_disk); out=$(printf '%q' "$out"); mkdir '$work/root' &&
    tar -xf '$work/rootfs.tar' -C '$work/root' && write_disk '$work/root'"
