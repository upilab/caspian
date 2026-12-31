#!/usr/bin/env python3
"""Writes the licenses of the work of others in Caspian's programs into the folder licenses/.

The licenses ask whoever passes the work on to include their texts. Each file
is for one thing that a release has, so a license stands only where it applies:

- caspian.txt: the libraries in `caspian`, the program on the host.
- initramfs.txt: the libraries in `caspian-init` and `caspian-guest`, and
  mke2fs, a program of its own beside them, with the C library in it.

The kernel, the builder disk and Cloud Hypervisor get theirs when they are
published (caspian_release/sources.py).

A test compares the files with the libraries, so a new library or version does
not go out without its license. Then run this and read what changed.
"""

import argparse
import os
import re
import sys
from pathlib import Path

from caspian_release.common import REPO, StopError, run
from caspian_release.sources import write_sections

FOLDER = REPO / "licenses"
PROGRAMS = {
    "caspian.txt": ("./cmd/caspian",),
    "initramfs.txt": ("./cmd/caspian-init", "./cmd/caspian-guest"),
}
# MKE2FS is what else the initramfs has, with the files of its licenses.
MKE2FS = {
    "mke2fs of e2fsprogs, a program of its own": "e2fsprogs.NOTICE",
    "libuuid of e2fsprogs, in mke2fs": "libuuid.COPYRIGHT",
    "libcom_err of e2fsprogs, in mke2fs": "libcom_err.COPYRIGHT",
    "musl, the C library in mke2fs": "musl.COPYRIGHT",
}
# LICENSE matches the files at the top of a library that a license may ask to pass on.
LICENSE = re.compile(r"(licen[cs]e|copying|notice|patents)(\.(md|txt))?", re.IGNORECASE)


def libraries(programs: tuple[str, ...]) -> dict[str, Path]:
    """Returns the folder of Go's standard library and of each library that the programs are built with."""
    # For the platform of the releases, since a library may be only for another one.
    platform = os.environ | {"GOOS": "linux", "GOARCH": "amd64", "CGO_ENABLED": "0"}
    form = "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}\t{{.Dir}}{{end}}{{end}}"
    listed = run("go", "list", "-deps", "-f", form, *programs, env=platform)

    found = {"the Go standard library": Path(run("go", "env", "GOROOT"))}
    for line in sorted(set(listed.splitlines()) - {""}):
        name, folder = line.split("\t")
        found[name] = Path(folder)
    return found


def write(folder: Path) -> None:
    """Writes the file of each program."""
    for file, programs in PROGRAMS.items():
        sections = []
        for name, source in libraries(programs).items():
            texts = [path for path in sorted(source.iterdir()) if LICENSE.fullmatch(path.name)]
            if not texts:
                raise StopError(f"{name} has no license file in {source}: find its license before Caspian uses it")
            sections += [(name, path.read_text()) for path in texts]

        if file == "initramfs.txt":
            for name, source in MKE2FS.items():
                sections.append((name, (REPO / "components" / "initramfs" / source).read_text()))

        write_sections(folder / file, sections)


def main(args: list[str]) -> int:
    """Runs the command line; returns the exit code."""
    parser = argparse.ArgumentParser(description="Write the licenses of the libraries in Caspian's programs.")
    parser.parse_args(args)

    try:
        write(FOLDER)
    except StopError as error:
        print(f"licenses: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
