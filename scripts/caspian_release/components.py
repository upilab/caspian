"""The kernel, Cloud Hypervisor and the builder disk: their pins, downloads and new builds.

components.toml pins the version of each that releases use, with a hash of the
files in components/<name>/ that built it, the checksum of its file and the day it was built.
"""

import gzip
import hashlib
import json
import shutil
import tomllib
from dataclasses import dataclass
from datetime import UTC, date, datetime
from pathlib import Path

from . import gitlab
from .common import REPO, WORK, StopError, run, sha256

PINS = REPO / "components.toml"
NAMES = ("kernel", "cloud-hypervisor", "builder")
FIELDS = ("version", "inputs", "sha256", "built")
# FILES are what the components' build scripts write.
FILES = {"kernel": "vmlinux", "cloud-hypervisor": "cloud-hypervisor", "builder": "builder.ext4"}
HEADER = """\
# The component versions releases use. scripts/release.py --rebuild <component>
# builds and publishes a new version and updates this file; do not edit it by
# hand. inputs is a hash of the files that built the version, those in
# components/<name>/, so a build notices files that changed without a new
# version. sha256 is the checksum of the component's file, before compression:
# our builds download the file from GitLab, and accept no other one. An
# installed Caspian downloads the same file from GitHub. built is the day of the
# build.
"""


@dataclass
class Component:
    """A version of a component on this machine: its folder has the description and the file to download."""

    name: str
    version: str
    folder: Path

    @property
    def description(self) -> dict:
        """Returns component.json, which names the file, its compressed copy and its checksum."""
        return json.loads((self.folder / "component.json").read_text())

    @property
    def download(self) -> Path:
        """Returns the file that is published: compressed, except for Cloud Hypervisor, which is small."""
        return self.folder / (self.description.get("download") or self.description["file"])


def load() -> dict[str, dict[str, str]]:
    """Returns the pins."""
    with PINS.open("rb") as file:
        return tomllib.load(file)


def save(pins: dict[str, dict[str, str]]) -> None:
    """Writes the pins, in the order of NAMES."""
    lines = [HEADER]
    for name in NAMES:
        lines.append(f"\n[{name}]\n")
        lines += [f'{field} = "{pins[name][field]}"\n' for field in FIELDS]
    PINS.write_text("".join(lines))


def inputs(name: str) -> str:
    """Returns the hash of the files that build a component, as they are now: of their names and their contents."""
    folder = REPO / "components" / name
    files = {f"./{path.relative_to(folder)}": path for path in folder.rglob("*") if path.is_file()}
    lines = [f"{sha256(files[file])}  {file}\n" for file in sorted(files)]
    return hashlib.sha256("".join(lines).encode()).hexdigest()[:12]


def unpacked_sha256(path: Path, file: str) -> str:
    """Returns the checksum of a component's file, before its compression."""
    if path.name == file:
        return sha256(path)
    unpacked = path.with_suffix(".unpacked")
    try:
        with gzip.open(path) as source, unpacked.open("wb") as target:
            shutil.copyfileobj(source, target)
        return sha256(unpacked)
    except (OSError, EOFError) as error:
        return f"nothing, since {path.name} is broken ({error})"
    finally:
        unpacked.unlink(missing_ok=True)


def fetch(name: str, pin: dict[str, str]) -> Component:
    """Makes sure that WORK has the pinned version of a component, and that it is the pinned file.

    The registry takes another upload of a file at any time, so its own checksum proves nothing. A
    file is downloaded once.
    """
    version, folder = pin["version"], WORK / "gitlab" / name / pin["version"]
    folder.mkdir(parents=True, exist_ok=True)
    component = Component(name, version, folder)

    if not (folder / "component.json").exists():
        gitlab.download(f"caspian-{name}", version, "component.json", folder)
    if not component.download.exists():
        print(f"{name} {version}: downloading {component.download.name}", flush=True)
        gitlab.download(f"caspian-{name}", version, component.download.name, folder)

    described = component.description["sha256"]
    found = unpacked_sha256(component.download, component.description["file"])
    if not pin["sha256"] == described == found:
        shutil.rmtree(folder)
        raise StopError(
            f"{name} {version} in the registry is not the pinned one: components.toml has the checksum "
            f"{pin['sha256']}, its description {described}, and its file {found}"
        )

    print(f"{name} {version}: pinned, verified")
    return component


def new_version(name: str) -> str:
    """Returns the version that a new build of a component gets.

    It is the upstream version that the build script prints, with the commit, and for the builder
    the time too, since it is built from that day's packages.
    """
    commit = run("git", "rev-parse", "--short=7", "HEAD")
    upstream = run(REPO / "components" / name / "build.sh", "--version")
    if name == "kernel":
        return f"{upstream}-{commit}"
    if name == "builder":
        return f"{upstream}-{datetime.now(UTC):%Y%m%d.%H%M}-{commit}"
    return upstream


def rebuild(name: str) -> Component:
    """Builds a new version of a component from the files that the repository has now."""
    version = new_version(name)
    folder = WORK / "components" / f"{name}-{version}"
    shutil.rmtree(folder, ignore_errors=True)
    folder.mkdir(parents=True)

    print(f"{name} {version}: building", flush=True)
    run(REPO / "components" / name / "build.sh", WORK / f"{name}-work", folder)

    file = folder / FILES[name]
    if name != "cloud-hypervisor":
        run("gzip", "-9", "--keep", "--force", file)
    describe(name, version, file, folder / "component.json")
    return Component(name, version, folder)


def describe(name: str, version: str, file: Path, target: Path) -> None:
    """Writes the description of a component's file, as Caspian reads it (internal/selfupdate/manifest.go)."""
    description = {"name": name, "version": version, "file": file.name}
    if file.with_name(f"{file.name}.gz").exists():
        description["download"] = f"{file.name}.gz"
    target.write_text(json.dumps(description | {"sha256": sha256(file)}, indent=2) + "\n")


def publish_and_pin(component: Component) -> None:
    """Publishes a new version in GitLab, and pins it in components.toml."""
    package = f"caspian-{component.name}"
    gitlab.upload(package, component.version, component.download)
    gitlab.upload(package, component.version, component.folder / "component.json")
    pins = load()
    values = (component.version, inputs(component.name), component.description["sha256"], f"{datetime.now(UTC):%F}")
    pins[component.name] = dict(zip(FIELDS, values, strict=True))
    save(pins)


def pinned(rebuilt: list[str]) -> list[Component]:
    """Returns the pinned components, but for those that are built anew.

    Each must have been built from the files that the repository has now.
    """
    found = []
    for name, pin in load().items():
        if name in rebuilt:
            continue
        if inputs(name) != pin["inputs"]:
            raise StopError(f"the files that build {name} changed since {pin['version']}: add --rebuild {name}")
        found.append(fetch(name, pin))
        age = (date.today() - date.fromisoformat(pin["built"])).days
        if name == "builder" and age > 30:
            print(f"warning: the builder disk has Ubuntu's packages of {age} days ago; --rebuild builder renews it")
    return found
