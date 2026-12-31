"""The GitLab project: its packages, and the releases that point to them.

A release's files are the generic package caspian/<version>, and each version
of a component is caspian-<component>/<version>. The functions need
GITLAB_TOKEN: read_api to download, api to publish.
"""

import json
import os
import urllib.request
from pathlib import Path

from .common import StopError
from .web import HTTPStopError, call, call_with_file

API = "https://gitlab.com/api/v4/projects/shapim%2Fcaspian"
WEB = "https://gitlab.com/shapim/caspian"


def token() -> dict[str, str]:
    """Returns the header with the token."""
    if not os.environ.get("GITLAB_TOKEN"):
        raise StopError("GITLAB_TOKEN is not set")
    return {"PRIVATE-TOKEN": os.environ["GITLAB_TOKEN"]}


def address(package: str, version: str, name: str) -> str:
    """Returns the address of a file in a package."""
    return f"{API}/packages/generic/{package}/{version}/{name}"


def download(package: str, version: str, name: str, folder: Path) -> Path:
    """Downloads a file of a package into a folder. A stopped download leaves no half file there."""
    target = folder / name
    data = call(urllib.request.Request(address(package, version, name), headers=token()))
    part = folder / f"{name}.part"
    part.write_bytes(data)
    return part.rename(target)


def upload(package: str, version: str, path: Path) -> None:
    """Publishes a file in a package. Uploading the same file twice is harmless."""
    call_with_file(address(package, version, path.name), "PUT", token(), path)
    print(f"published {package}/{version}/{path.name}", flush=True)


def create_release(version: str, folder: Path) -> None:
    """Creates the GitLab Release of a tag, with the changes as its notes and links to every file.

    A release that exists already is left as it is.
    """
    page = f"{WEB}/-/blob/v{version}/doc/getting_started.md"
    links = [{"name": "Install Caspian", "url": page, "link_type": "runbook"}]
    for path in sorted(folder.iterdir()):
        links.append({"name": path.name, "url": address("caspian", version, path.name), "link_type": "package"})

    # The initramfs is one of these files; the other components have packages of their own.
    for component in json.loads((folder / "manifest.json").read_text())["components"]:
        if component["name"] != "initramfs":
            name, own = component["name"], component["version"]
            url = address(f"caspian-{name}", own, component.get("download") or component["file"])
            links.append({"name": f"{name} {own}", "url": url, "link_type": "package"})

    changes = (folder / "CHANGES.md").read_text()
    data = {
        "name": f"Caspian {version}",
        "tag_name": f"v{version}",
        "description": f"To install or update, follow [Install Caspian]({page}).\n\n{changes}",
        "assets": {"links": links},
    }

    headers = token() | {"Content-Type": "application/json"}
    try:
        call(urllib.request.Request(f"{API}/releases", json.dumps(data).encode(), headers, method="POST"))
        print(f"GitLab Release v{version} created")
    except HTTPStopError as error:
        if error.status != 409:
            raise
        print(f"GitLab Release v{version} exists already; left as it is")
