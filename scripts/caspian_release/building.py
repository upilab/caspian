"""Building: the files of a local build or of a release, always in the same way.

A build has the folder WORK/<version>, and what users get is in its folder
"release": the program, the initramfs, the manifest of the components, the
version and the checksums.
"""

import base64
import json
import os
import shutil
from pathlib import Path

from . import components, sources
from .changelog import CHANGELOG, prerelease, select_version, unreleased
from .common import REPO, WORK, StopError, run, step, succeeds
from .components import Component
from .signature import write_sums

GOVULNCHECK = ("go", "run", "golang.org/x/vuln/cmd/govulncheck@v1.10.0")


def check_tools(rebuilt: list[str], more: tuple[str, ...] = ()) -> None:
    """Stops when a program that the build needs is missing."""
    needed = ["git", "go", "gzip", "gcc", "make", "musl-gcc", *more]
    if "kernel" in rebuilt:
        needed += ["flex", "bison", "bc"]
    if "builder" in rebuilt:
        needed += ["podman", "mke2fs"]
    if missing := [tool for tool in needed if not shutil.which(tool)]:
        raise StopError(
            f"missing programs: {' '.join(missing)} (on Ubuntu: sudo apt install golang-go build-essential musl-tools "
            "xz-utils file e2fsprogs; for the kernel also flex bison bc libelf-dev libssl-dev, for the builder podman)"
        )


def build(version: str, parts: list[Component]) -> Path:
    """Builds the files, and returns their folder."""
    out = WORK / version
    shutil.rmtree(out, ignore_errors=True)
    folder = out / "release"
    folder.mkdir(parents=True)

    step(f"Building Caspian {version}")
    run(REPO / "components" / "initramfs" / "build.sh", WORK / "initramfs-work", folder, version)

    # The manifest names every component with its checksum. The initramfs is built here; the others are not.
    descriptions = {"initramfs": out / "initramfs.component.json"}
    components.describe("initramfs", version, folder / "initramfs.cpio.gz", descriptions["initramfs"])
    for part in parts:
        descriptions[part.name] = part.folder / "component.json"
    order = ("kernel", "initramfs", "cloud-hypervisor", "builder")
    listed = [json.loads(descriptions[name].read_text()) for name in order]
    manifest = json.dumps({"version": version, "components": listed}, indent=2) + "\n"
    (folder / "manifest.json").write_text(manifest)
    (folder / "VERSION").write_text(f"{version}\n")

    # Only for the platform Caspian tests and supports: Linux on x86_64.
    program = folder / "caspian-linux-amd64"
    packed = base64.b64encode(manifest.encode()).decode()
    flags = f"-s -w -X main.version={version} -X caspian/internal/selfupdate.manifestBase64={packed}"
    platform = os.environ | {"CGO_ENABLED": "0", "GOOS": "linux", "GOARCH": "amd64"}
    # Go would write what Git knows into the program, such as the last tag. Each clone knows another one, and the
    # commit on GitHub is not ours, so nobody else could build the same file.
    run("go", "build", "-buildvcs=false", "-trimpath", "-o", program, "-ldflags", flags, "./cmd/caspian", env=platform)

    # The program reads its manifest to show these versions: one that it cannot read stops the build here.
    shown = run(program, "--version")
    if missing := [part["name"] for part in listed if part["version"] not in shown]:
        raise StopError(f"{program.name} does not read its manifest: {', '.join(missing)} missing in:\n{shown}")

    # No build with a known vulnerability in the code it reaches, the Go standard library included.
    run(*GOVULNCHECK, "-mode=binary", program)

    write_sums(folder)
    print(manifest, end="")
    return folder


def complete(folder: Path, parts: list[Component]) -> None:
    """Adds the components, so that `caspian setup` run from the folder needs no download."""
    for part in parts:
        target = folder / "components" / part.name / part.version
        target.mkdir(parents=True)
        shutil.copyfile(part.download, target / part.download.name)


def add_sources(folder: Path, version: str, changes: str) -> None:
    """Adds what only a release has: the changes, the licenses, and the sources that go with it.

    The license of e2fsprogs asks for its source beside the mke2fs in the initramfs.
    """
    step("Adding the changes, the licenses and the sources")
    (folder / "CHANGES.md").write_text(changes + "\n")
    for name in ("LICENSE", "NOTICE"):
        shutil.copyfile(REPO / name, folder / name)
    # As for the components: caspian-licenses.txt, initramfs-licenses.txt.
    for path in (REPO / "licenses").iterdir():
        shutil.copyfile(path, folder / f"{path.stem}-licenses.txt")
    for archive in (WORK / "initramfs-work" / "mke2fs-work").glob("e2fsprogs-*.tar.xz"):
        shutil.copyfile(archive, folder / archive.name)

    sources.pack(version, folder)
    write_sums(folder)


def add_archive(folder: Path, version: str, parts: list[Component]) -> None:
    """Adds the complete folder as one file, for a tester who cannot reach GitLab."""
    name = f"caspian-{version}"
    whole = folder.parent / name
    shutil.copytree(folder, whole)
    complete(whole, parts)

    nobody = ("--owner=0", "--group=0", "--numeric-owner")
    run("tar", "-C", folder.parent, *nobody, "-cf", folder / f"{name}-linux-amd64.tar", name)
    shutil.rmtree(whole)
    write_sums(folder)


def check_clean() -> None:
    """Stops when the working tree has uncommitted changes: a build is always the source of one commit."""
    if run("git", "status", "--porcelain"):
        raise StopError("the working tree has uncommitted changes")


def build_local(base: str, rebuilt: list[str]) -> None:
    """Builds the next local version."""
    check_tools(rebuilt)
    check_clean()
    if not succeeds("git", "fetch", "--quiet", "--tags", "origin"):
        print("warning: cannot fetch from origin; the version is based on the local tags")

    # A new changelog has no changes yet, and a build may still be useful.
    changes = unreleased(CHANGELOG.read_text()) or "### Changed\n- A local build."
    tags = run("git", "tag", "--list", "v*").splitlines()
    # "local" makes it a pre-release: its version never equals a release's, and self-update replaces it with that one.
    version = prerelease(select_version(changes, tags, requested=base), "local", tags, WORK)

    step("Components")
    parts = components.pinned(rebuilt) + [components.rebuild(name) for name in rebuilt]
    folder = build(version, parts)
    complete(folder, parts)

    step(f"Built {version}. Install it, or update to it, with:")
    print(f"{folder}/caspian-linux-amd64 setup")
