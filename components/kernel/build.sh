#!/usr/bin/env bash
# Builds the kernel component, Caspian's guest kernel (vmlinux): the upstream
# Linux release named in source.sh, configured with Cloud Hypervisor's guest
# defconfig plus caspian.config. It needs no root, only the usual kernel build
# tools (build-essential, flex, bison, bc, libelf-dev, libssl-dev).
#
# Usage: components/kernel/build.sh <work folder> <output folder>
#        components/kernel/build.sh --version     prints the Linux release
set -euo pipefail

here="$(dirname "$(realpath "$0")")"
# shellcheck source=components/kernel/source.sh
source "$here/source.sh"
if [[ "${1:-}" == "--version" ]]; then
    echo "$kernel_version"
    exit 0
fi
work_dir="$(realpath -m "${1:?usage: build.sh <work folder> <output folder>}")"
out_dir="$(realpath -m "${2:?usage: build.sh <work folder> <output folder>}")"
fragment="$here/caspian.config"
mkdir -p "$work_dir" "$out_dir"
cd "$work_dir"

# download <url> <file> <sha256>: fetches a file once and checks its checksum.
download() {
    if [[ ! -f "$2" ]]; then
        curl -fsSL --retry 3 -o "$2.part" "$1"
        mv "$2.part" "$2"
    fi
    echo "$3  $2" | sha256sum --check --quiet
}

download "https://cdn.kernel.org/pub/linux/kernel/v7.x/linux-${kernel_version}.tar.xz" \
    "linux-${kernel_version}.tar.xz" "$kernel_sha256"
download "https://raw.githubusercontent.com/cloud-hypervisor/linux/${base_commit}/arch/x86/configs/ch_defconfig" \
    "ch_defconfig" "$base_sha256"

src="linux-${kernel_version}"
if [[ ! -d "$src" ]]; then
    tar -xf "linux-${kernel_version}.tar.xz"
fi

# The kernel names who built it, where, when and how often, and every VM can
# read that (/proc/version). These are the same for every build: no name of a
# person or a machine, and the date of the Linux release.
KBUILD_BUILD_USER=caspian
KBUILD_BUILD_HOST=caspian
KBUILD_BUILD_TIMESTAMP="$(date -u -r "$src/Makefile")"
KBUILD_BUILD_VERSION=1
export KBUILD_BUILD_USER KBUILD_BUILD_HOST KBUILD_BUILD_TIMESTAMP KBUILD_BUILD_VERSION

cp ch_defconfig "$src/arch/x86/configs/ch_defconfig"
make -C "$src" --quiet ch_defconfig
"$src/scripts/kconfig/merge_config.sh" -m -O "$src" "$src/.config" "$fragment" >/dev/null
make -C "$src" --quiet olddefconfig

# Every option of the fragment must have survived olddefconfig.
missing=0
while IFS= read -r line; do
    if ! grep -qxF "$line" "$src/.config"; then
        echo "kernel option not applied: $line" >&2
        missing=1
    fi
done < <(grep -E '^(CONFIG_|# CONFIG_)' "$fragment")
((missing == 0))

make -C "$src" --quiet -j"$(nproc)" vmlinux
cp "$src/vmlinux" "$out_dir/vmlinux"
cp "$src/.config" "$out_dir/config"
echo "Built $out_dir/vmlinux (Linux ${kernel_version}, $(du -h "$out_dir/vmlinux" | cut -f1))"
