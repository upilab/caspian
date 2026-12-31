"""Publishing: a release of GitLab goes to GitHub, unchanged, with the components that it needs."""

import gzip
import json
import shutil
import tarfile
import tempfile
from pathlib import Path

from . import github, gitlab, signature, sources
from .common import StopError, run, step, succeeds
from .components import unpacked_sha256
from .github import Repository
from .signature import SUMS, check_sums

MAIN = "upilab/caspian"
COMPONENTS = f"{MAIN}-components"

COMPONENTS_README = f"""\
# Components of Caspian

What [Caspian]({github.WEB}/{MAIN}) needs beside its program: the Linux kernel of its VMs, the disk that builds \
images, and Cloud Hypervisor. Caspian downloads them by itself and checks them. You need nothing from here to use it.

Each version of a component is a [release]({github.WEB}/{COMPONENTS}/releases), with its licenses and, where a license \
asks for it, its source. The scripts that build the components are in \
[`components/`]({github.WEB}/{MAIN}/tree/main/components) of Caspian.
"""


def has(folder: Path, reference: str) -> bool:
    """Reports whether a clone has a commit or a tag."""
    return succeeds("git", "rev-parse", "--verify", "--quiet", reference, cwd=folder)


def download_release(version: str, files: Path) -> None:
    """Downloads the files of a release, and stops unless the release key signed every one of them."""
    for name in (SUMS, signature.SIGNATURE):
        gitlab.download("caspian", version, name, files)
    signature.verify(files)

    for line in (files / SUMS).read_text().splitlines():
        gitlab.download("caspian", version, line.split("  ", 1)[1], files)
    check_sums(files)

    signed_version = (files / "VERSION").read_text().strip()
    if signed_version != version:
        raise StopError(f"these are the files of {signed_version}")
    print(f"{len(list(files.iterdir()))} files, signed with the release key")


def publish_component(repository: Repository, component: dict, work: Path) -> None:
    """Publishes one version of a component with its licenses and its source, unless GitHub has it."""
    name, tag = component["name"], f"{component['name']}-{component['version']}"
    if repository.is_published(tag):
        print(f"{tag}: on GitHub already")
        return

    folder = work / tag
    folder.mkdir()
    file = component["file"]
    packed = gitlab.download(f"caspian-{name}", component["version"], component.get("download") or file, folder)
    # The manifest has the checksum of the file before its compression.
    found = unpacked_sha256(packed, file)
    if found != component["sha256"]:
        raise StopError(f"{tag} is not the one of the signed manifest, but {found}")

    unpacked = work / file
    with packed.open("rb") if packed.name == file else gzip.open(packed) as source, unpacked.open("wb") as target:
        shutil.copyfileobj(source, target)
    sources.collect(name, unpacked, folder)

    notes = f"The {name} of [Caspian]({github.WEB}/{MAIN}), which downloads it by itself. "
    notes += f"The licenses are in `{name}-licenses.txt`.\n"
    repository.publish(tag, f"{name} {component['version']}", notes, folder, latest=False, prerelease=False)
    shutil.rmtree(folder)
    unpacked.unlink()


def publish_components(repository: Repository, files: Path, work: Path) -> None:
    """Publishes the components of a release that GitHub does not have yet."""
    clone = work / "components"
    repository.clone(clone)

    # A release belongs to a commit, so the repository needs a first one.
    if not has(clone, "HEAD"):
        (clone / "README.md").write_text(COMPONENTS_README)
        run("git", "add", "README.md", cwd=clone)
        run("git", "commit", "--quiet", "-m", "Say what this repository holds", cwd=clone)
        run("git", "push", "--quiet", "origin", "main", cwd=clone)

    for component in json.loads((files / "manifest.json").read_text())["components"]:
        # The initramfs is a file of the release itself.
        if component["name"] != "initramfs":
            publish_component(repository, component, work)


def push_source(repository: Repository, version: str, files: Path, work: Path) -> None:
    """Adds the source of a release as one commit with its tag, unless GitHub has it."""
    clone, tag = work / "caspian", f"v{version}"
    repository.clone(clone)
    is_there = has(clone, f"refs/tags/{tag}")
    if is_there:
        run("git", "checkout", "--quiet", tag, cwd=clone)

    # The whole tree is replaced.
    for path in clone.iterdir():
        if path.name != ".git":
            shutil.rmtree(path) if path.is_dir() and not path.is_symlink() else path.unlink()
    with tarfile.open(files / f"caspian-{version}-source.tar.gz") as archive:
        archive.extractall(clone, filter="data")

    # --force, because the source's own .gitignore names files that the source has.
    run("git", "add", "--all", "--force", cwd=clone)
    if is_there:
        if run("git", "status", "--porcelain", cwd=clone):
            raise StopError(f"the tag {tag} is on GitHub with another source")
        print(f"{tag} is on GitHub already, with this source")
        return

    message = work / "message"
    message.write_text(f"Caspian {version}\n\n{(files / 'CHANGES.md').read_text()}")
    run("git", "commit", "--quiet", "--allow-empty", "--cleanup=verbatim", "--file", message, cwd=clone)
    run("git", "tag", "--annotate", "--cleanup=verbatim", "--file", message, tag, cwd=clone)

    run("git", "push", "--quiet", "--atomic", "origin", "main", tag, cwd=clone)
    print("pushed", run("git", "log", "-1", "--format=%h by %an <%ae>", cwd=clone), "with the tag", tag)


def publish(version: str, main: Repository, components: Repository) -> None:
    """Publishes a release with everything that it needs: first what others refer to."""
    with tempfile.TemporaryDirectory() as folder:
        work = Path(folder)
        files = work / "files"
        files.mkdir()

        step(f"Downloading Caspian {version} from GitLab")
        download_release(version, files)
        # The complete folder of a pre-release is for testers without GitHub.
        (files / f"caspian-{version}-linux-amd64.tar").unlink(missing_ok=True)

        step("The components")
        publish_components(components, files, work)

        step("The source")
        push_source(main, version, files, work)

        step("The release")
        page = f"{github.WEB}/{main.name}/blob/v{version}/doc/getting_started.md"
        notes = f"To install or update, follow [Getting started]({page}).\n\n{(files / 'CHANGES.md').read_text()}"
        final = "-" not in version
        main.publish(f"v{version}", f"Caspian {version}", notes, files, latest=final, prerelease=not final)
    step(f"Published Caspian {version} on GitHub")


def check(version: str, main: Repository, components: Repository) -> None:
    """Stops when the release cannot be published: what is found now is not found halfway."""
    gitlab.token()
    if missing := [tool for tool in ("git", "openssl", "debugfs") if not shutil.which(tool)]:
        raise StopError(f"missing programs: {' '.join(missing)} (on Ubuntu: sudo apt install git openssl e2fsprogs)")
    for repository in (main, components):
        repository.check_author()
        repository.releases("")
    if main.is_published(f"v{version}"):
        raise StopError(f"v{version} is on GitHub already: {github.WEB}/{main.name}/releases/tag/v{version}")
