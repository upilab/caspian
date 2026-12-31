#!/usr/bin/env bash
# The Cloud Hypervisor component: downloads the upstream static build named in
# source.sh and checks its checksum. Caspian publishes this build once for each
# version, and its releases name it. It needs no work folder.
#
# Usage: components/cloud-hypervisor/build.sh <work folder> <output folder>
#        components/cloud-hypervisor/build.sh --version     prints the upstream version
set -euo pipefail

here="$(dirname "$(realpath "$0")")"
# shellcheck source=components/cloud-hypervisor/source.sh
source "$here/source.sh"
if [[ "${1:-}" == "--version" ]]; then
    echo "$version"
    exit 0
fi
: "${1:?usage: build.sh <work folder> <output folder>}"
out="$(realpath -m "${2:?usage: build.sh <work folder> <output folder>}")"
url="https://github.com/cloud-hypervisor/cloud-hypervisor/releases/download/v${version}/cloud-hypervisor-static"
mkdir -p "$out"
curl -fsSL --retry 3 -o "$out/cloud-hypervisor.part" "$url"
echo "$sha256  $out/cloud-hypervisor.part" | sha256sum --check --quiet
chmod 755 "$out/cloud-hypervisor.part"
mv "$out/cloud-hypervisor.part" "$out/cloud-hypervisor"
