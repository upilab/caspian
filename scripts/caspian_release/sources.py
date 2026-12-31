"""The source that a release comes with: our own, and that of the work of others in its components.

Our own is the public copy: every file of a commit, but those that .gitattributes marks export-ignore.

A component holds the work of others. Their licenses ask whoever publishes it to include their texts
and, for the GPL and similar ones, the source. So a component is published with
<component>-licenses.txt, and the kernel and the builder disk with <component>-source.tar:

- kernel: the archive of Linux, the configuration and the script that build it.
- builder: the source packages of every Ubuntu package on the disk, in exactly its version, from
  Launchpad, which keeps all versions that Ubuntu published. It needs debugfs (e2fsprogs).
- cloud-hypervisor: no source, which its licenses do not ask for, but the licenses of the Rust
  libraries in it, from its Cargo.lock.
"""

import hashlib
import json
import re
import shutil
import tarfile
import tempfile
import tomllib
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from .common import REPO, StopError, run
from .web import call

LAUNCHPAD = "https://api.launchpad.net/1.0/ubuntu/+archive/primary"
CRATES = "https://static.crates.io/crates"
UPSTREAM = "https://raw.githubusercontent.com/cloud-hypervisor/cloud-hypervisor"
# LICENSE matches the files of a Rust library that hold its license.
LICENSE = re.compile(r"(licen[cs]e|copying|notice|copyright)[^/]*", re.IGNORECASE)
# LINK matches the target of a link in Markdown, and SCHEME one to the web, such as https:.
LINK = re.compile(r"\]\(([^) ]+)")
SCHEME = re.compile(r"[a-z][a-z0-9+.-]*:")
# DOWNLOADS is how many files are fetched at the same time.
DOWNLOADS = 6


def export(out: Path, commit: str = "HEAD", repo: Path = REPO) -> None:
    """Writes the files of a commit into a new folder, as the public copy holds them."""
    out.mkdir(parents=True)
    packed = out.with_name(f"{out.name}.tar")
    # git archive reads export-ignore from the commit's own .gitattributes.
    run("git", "archive", "--format=tar", "-o", packed, commit, cwd=repo)
    with tarfile.open(packed) as archive:
        archive.extractall(out, filter="data")
    packed.unlink()


def check_export(out: Path) -> None:
    """Stops when a file of the public copy names what the copy leaves out, or links to it.

    The reader cannot open it, and the name of a private file does not belong there.
    """
    files = [path for path in out.rglob("*") if path.is_file()]
    wrong = []
    for path in (path for path in files if path.suffix == ".md"):
        for link in LINK.findall(path.read_text()):
            target = link.partition("#")[0]
            if target and not SCHEME.match(target) and not (path.parent / target).exists():
                wrong.append(f"{path.relative_to(out)} links to {target}, which the public copy does not have")

    lines = [line.split() for line in (out / ".gitattributes").read_text().splitlines()]
    private = [line[0].lstrip("/") for line in lines if line[1:] == ["export-ignore"]]
    for path in (path for path in files if path.name != ".gitattributes"):
        data = path.read_bytes()
        wrong += [
            f"{path.relative_to(out)} names {name}, which is private" for name in private if name.encode() in data
        ]
    if wrong:
        raise StopError("\n".join(wrong))


def pack(version: str, folder: Path) -> None:
    """Writes the public copy of the last commit as one file into the folder of a release.

    It is the same for every run: its files are sorted, belong to nobody and have the commit's time.
    """
    source = folder.parent / "source"
    shutil.rmtree(source, ignore_errors=True)
    export(source)
    check_export(source)

    time = run("git", "log", "-1", "--format=%ct")
    nobody = ("--sort=name", "--owner=0", "--group=0", "--numeric-owner", f"--mtime=@{time}")
    run("tar", "-C", source, *nobody, "-czf", folder / f"caspian-{version}-source.tar.gz", ".")


def fetch(url: str, sha256: str = "") -> bytes:
    """Downloads a file and checks its checksum, when one is known."""
    for attempt in range(3):
        try:
            data = call(urllib.request.Request(url))
            break
        except StopError:
            if attempt == 2:
                raise
    if sha256 and hashlib.sha256(data).hexdigest() != sha256:
        raise StopError(f"{url}: the checksum does not match")
    return data


def source_variables(component: str) -> dict[str, str]:
    """Reads the versions and checksums in a component's source.sh."""
    text = (REPO / "components" / component / "source.sh").read_text()
    return dict(re.findall(r'^(\w+)="([^"]*)"$', text, re.MULTILINE))


def source_packages(status: str) -> list[tuple[str, str]]:
    """Returns the source package and its version of each installed package in dpkg's status file."""
    found = set()
    for paragraph in status.split("\n\n"):
        fields = dict(re.findall(r"^([A-Z][\w-]*): (.*)$", paragraph, re.MULTILINE))
        if "installed" not in fields.get("Status", "").split():
            continue
        # "Source: name (version)", without what equals the package's own.
        name, _, version = fields.get("Source", fields["Package"]).partition(" ")
        found.add((name, version.strip("()") or fields["Version"]))
    return sorted(found)


def package_files(package: tuple[str, str]) -> list[tuple[str, str]]:
    """Asks Launchpad for the files of a source package; returns the address and checksum of each."""
    name, version = package
    query = {"ws.op": "getPublishedSources", "source_name": name, "version": version, "exact_match": "true"}
    entries = json.loads(fetch(f"{LAUNCHPAD}?{urllib.parse.urlencode(query)}"))["entries"]
    if not entries:
        raise StopError(f"Launchpad does not have the source of {name} {version}")
    files = json.loads(fetch(entries[0]["self_link"] + "?ws.op=sourceFileUrls&include_meta=true"))
    return [(file["url"], file["sha256"]) for file in files]


def write_sections(path: Path, sections: list[tuple[str, str]]) -> None:
    """Writes titled texts into one file; those with the same text share it."""
    titles: dict[str, list[str]] = {}
    for title, text in sections:
        titles.setdefault(text.strip(), []).append(title)
    line = "=" * 80
    parts = ["\n".join([line, *users, line, "", text]) for text, users in titles.items()]
    path.write_text("\n\n".join(parts) + "\n")


def kernel(out: Path) -> None:
    """Collects Linux and what configures and builds it."""
    pins = source_variables("kernel")
    version = pins["kernel_version"]
    archive = f"linux-{version}.tar.xz"
    with tempfile.TemporaryDirectory() as folder:
        work = Path(folder)
        major = version.split(".")[0]
        (work / archive).write_bytes(
            fetch(f"https://cdn.kernel.org/pub/linux/kernel/v{major}.x/{archive}", pins["kernel_sha256"])
        )
        config = f"https://raw.githubusercontent.com/cloud-hypervisor/linux/{pins['base_commit']}"
        (work / "ch_defconfig").write_bytes(fetch(f"{config}/arch/x86/configs/ch_defconfig", pins["base_sha256"]))

        with tarfile.open(out / "kernel-source.tar", "w") as tar:
            tar.add(work / archive, archive)
            tar.add(work / "ch_defconfig", "ch_defconfig")
            tar.add(REPO / "components" / "kernel", "components/kernel")

        wanted = ("COPYING", "LICENSES/preferred/GPL-2.0", "LICENSES/exceptions/Linux-syscall-note")
        texts = {}
        with tarfile.open(work / archive) as tar:
            for member in tar:
                name = member.name.partition("/")[2]
                if name in wanted:
                    texts[name] = tar.extractfile(member).read().decode()
                if len(texts) == len(wanted):
                    break
        write_sections(out / "kernel-licenses.txt", [(f"Linux {version}: {name}", texts[name]) for name in wanted])


def builder(disk: Path, out: Path) -> None:
    """Collects the source packages of the Ubuntu packages on the builder disk, and their licenses."""
    with tempfile.TemporaryDirectory() as folder:
        work = Path(folder)
        for path in ("/var/lib/dpkg/status", "/usr/share/doc", "/usr/share/common-licenses"):
            run("debugfs", "-R", f"rdump {path} {work}", disk)
        packages = source_packages((work / "status").read_text())

        copyrights = [
            (f"the package {path.parent.name}", path.read_text(errors="replace"))
            for path in sorted((work / "doc").glob("*/copyright"))
        ]
        common = [
            (f"/usr/share/common-licenses/{path.name}", path.read_text(errors="replace"))
            for path in sorted((work / "common-licenses").iterdir())
        ]
        if not packages or not copyrights or not common:
            raise StopError(f"{disk} has no packages or no licenses: is it the builder disk?")
        write_sections(out / "builder-licenses.txt", copyrights + common)

        sources = work / "sources"
        with ThreadPoolExecutor(DOWNLOADS) as pool:
            files = {}
            for package, found in zip(packages, pool.map(package_files, packages), strict=True):
                files |= {url: (package[0], sha256) for url, sha256 in found}

            def save(url: str) -> None:
                name, sha256 = files[url]
                path = sources / name / urllib.parse.unquote(url.rsplit("/", 1)[1])
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(fetch(url, sha256))

            list(pool.map(save, files))

        with tarfile.open(out / "builder-source.tar", "w") as tar:
            tar.add(sources, "packages")
            tar.add(REPO / "components" / "builder", "components/builder")
    print(f"builder: {len(packages)} source packages, {len(files)} files")


def cloud_hypervisor(out: Path) -> None:
    """Collects the licenses of Cloud Hypervisor and of every Rust library that its build names."""
    version = source_variables("cloud-hypervisor")["version"]
    sections = [
        (f"Cloud Hypervisor {version}: {name}", fetch(f"{UPSTREAM}/v{version}/LICENSES/{name}.txt").decode())
        for name in ("Apache-2.0", "BSD-3-Clause")
    ]
    lock = tomllib.loads(fetch(f"{UPSTREAM}/v{version}/Cargo.lock").decode())
    crates = [p for p in lock["package"] if p.get("source", "").startswith("registry+")]

    def licenses(crate: dict) -> list[tuple[str, str]]:
        name = f"{crate['name']}-{crate['version']}"
        data = fetch(f"{CRATES}/{crate['name']}/{name}.crate", crate["checksum"])
        with tempfile.TemporaryFile() as file:
            file.write(data)
            file.seek(0)
            with tarfile.open(fileobj=file) as tar:
                members = [m for m in tar if m.isfile() and LICENSE.fullmatch(m.name.partition("/")[2])]
                texts = [tar.extractfile(m).read().decode(errors="replace") for m in members]
                if texts:
                    return [(f"the Rust library {name}", text) for text in texts]
                manifest = tomllib.loads(tar.extractfile(f"{name}/Cargo.toml").read().decode())["package"]
        # Some libraries name their license and do not ship its text.
        text = f"License: {manifest.get('license', 'not named')}\nSource: {manifest.get('repository', 'not named')}"
        return [(f"the Rust library {name}, which has no license file", text)]

    with ThreadPoolExecutor(DOWNLOADS) as pool:
        for found in pool.map(licenses, crates):
            sections += found
    write_sections(out / "cloud-hypervisor-licenses.txt", sections)
    print(f"cloud-hypervisor: {len(crates)} Rust libraries")


def collect(component: str, file: Path, out: Path) -> None:
    """Writes the licenses and the source of a component into a folder. file is the component's own."""
    if component == "kernel":
        kernel(out)
    elif component == "builder":
        builder(file, out)
    elif component == "cloud-hypervisor":
        cloud_hypervisor(out)
    else:
        raise StopError(
            f"{component}: nobody knows its licenses and its source yet (scripts/caspian_release/sources.py)"
        )
