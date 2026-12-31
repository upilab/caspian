#!/usr/bin/env bash
# Builds the static mke2fs that the initramfs carries, so the guest can format
# a new instance's blank disks and the host needs no file-system tools: the
# e2fsprogs release named in source.sh. It needs no root, only gcc, make, musl
# (musl-tools) and the headers of Linux; e2fsprogs uses its own copies of
# libuuid and libblkid.
#
# The program holds the C library, since the initramfs has none. It is musl, and
# not the GNU C Library, whose license asks for its source beside the program.
#
# Usage: components/initramfs/build-mke2fs.sh <work folder> <output folder>
set -euo pipefail

here="$(dirname "$(realpath "$0")")"
# shellcheck source=components/initramfs/source.sh
source "$here/source.sh"
version="$e2fsprogs_version"
sha256="$e2fsprogs_sha256"

work_dir="$(realpath -m "${1:?usage: build-mke2fs.sh <work folder> <output folder>}")"
out_dir="$(realpath -m "${2:?usage: build-mke2fs.sh <work folder> <output folder>}")"
mkdir -p "$work_dir" "$out_dir"
cd "$work_dir"

archive="e2fsprogs-${version}.tar.xz"
if [[ ! -f "$archive" ]]; then
    curl -fsSL --retry 3 -o "$archive.part" \
        "https://cdn.kernel.org/pub/linux/kernel/people/tytso/e2fsprogs/v${version}/${archive}"
    mv "$archive.part" "$archive"
fi
echo "$sha256  $archive" | sha256sum --check --quiet

rm -rf "e2fsprogs-${version}"
tar -xf "$archive"
cd "e2fsprogs-${version}"

# header prints the comment at the top of a source file, without its marks.
header() {
    sed '/\*\//q' "$1" | sed -e '1d' -e '$d' -e 's/^ \*//' -e 's/^ //'
}

# same_license <file> compares a license of this release of e2fsprogs, on
# standard input, with our copy, which licenses/initramfs.txt has.
same_license() {
    cmp - "$here/$1" || {
        echo "build-mke2fs: the license in $here/$1 is not the one of e2fsprogs $version: copy it," \
            "and run scripts/licenses.py" >&2
        exit 1
    }
}
# The NOTICE names the licenses of two libraries, and leaves out their texts.
same_license e2fsprogs.NOTICE <NOTICE
header lib/uuid/gen_uuid.c | same_license libuuid.COPYRIGHT
header lib/et/com_err.c | same_license libcom_err.COPYRIGHT

# musl-gcc sees only musl's headers. The headers of Linux come after them, in a
# folder of their own, so that none of the GNU C Library's is found.
headers="$work_dir/linux-headers"
rm -rf "$headers"
mkdir "$headers"
for name in linux asm-generic "$(gcc -print-multiarch)/asm"; do
    ln -s "/usr/include/$name" "$headers/$(basename "$name")"
done
CC="musl-gcc -idirafter $headers" ./configure --quiet --disable-nls --disable-fuse2fs --disable-defrag --disable-uuidd \
    --disable-debugfs --disable-imager --disable-resizer --disable-e2initrd-helper \
    --without-libarchive LDFLAGS=-static
make --quiet -j"$(nproc)" libs
make --quiet -C misc mke2fs
strip misc/mke2fs
cp misc/mke2fs "$out_dir/mke2fs"
# The initramfs has no libraries, so the binary must be static: no ELF
# interpreter (readelf comes with gcc's binutils).
if readelf -l "$out_dir/mke2fs" | grep -q 'program interpreter'; then
    echo "build-mke2fs: $out_dir/mke2fs is not static" >&2
    exit 1
fi
