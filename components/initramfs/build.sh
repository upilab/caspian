#!/usr/bin/env bash
# Builds the initramfs component: caspian-init, the program that starts the
# VM, as /init, with a static mke2fs (build-mke2fs.sh), and the release folder
# for /opt/caspian with caspian-guest, packed by mkinitramfs. Unlike the other
# components it is not pinned in components.toml: every release builds it, with
# the release's version, since it carries both programs.
#
# Usage: components/initramfs/build.sh <work folder> <output folder> <Caspian version>
set -euo pipefail

usage="usage: build.sh <work folder> <output folder> <Caspian version>"
work_dir="$(realpath -m "${1:?$usage}")"
out_dir="$(realpath -m "${2:?$usage}")"
version="${3:?$usage}"
here="$(dirname "$(realpath "$0")")"
mkdir -p "$work_dir" "$out_dir"

"$here/build-mke2fs.sh" "$work_dir/mke2fs-work" "$work_dir"
cd "$here/../.."
rm -rf "$work_dir/release"
for program in caspian-init caspian-guest; do
    output="$work_dir/$program"
    [[ "$program" == caspian-guest ]] && output="$work_dir/release/bin/$program"
    # Without what Git knows, which differs between clones, so that the program is the same everywhere.
    CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags "-s -w -X main.version=$version" -o "$output" "./cmd/$program"
done
go run ./components/initramfs/mkinitramfs -init "$work_dir/caspian-init" -mke2fs "$work_dir/mke2fs" \
    -opt "$work_dir/release" -o "$out_dir/initramfs.cpio.gz"
echo "Built $out_dir/initramfs.cpio.gz (caspian-init and caspian-guest $version)"
