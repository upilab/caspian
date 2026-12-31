"""A repository on GitHub: its releases, and what Git needs to add to it.

The functions need GITHUB_TOKEN, with the permission "Contents: read and write"
for the repository. Git must reach GitHub with the same token.
"""

import json
import os
import tempfile
import urllib.parse
import urllib.request
from pathlib import Path

from .common import StopError, run, sha256
from .web import call, call_with_file

WEB = "https://github.com"
API = "https://api.github.com"
UPLOADS = "https://uploads.github.com"


def token() -> dict[str, str]:
    """Returns the header with the token."""
    if not os.environ.get("GITHUB_TOKEN"):
        raise StopError("GITHUB_TOKEN is not set")
    return {"Authorization": f"Bearer {os.environ['GITHUB_TOKEN']}"}


class Repository:
    """A repository on GitHub, with its releases."""

    def __init__(self, name: str):
        self.name = name

    def api(self, method: str, path: str, data: dict | None = None) -> object:
        """Calls GitHub's API below this repository, and returns the answer."""
        body = None if data is None else json.dumps(data).encode()
        headers = token() | {"Accept": "application/vnd.github+json", "Content-Type": "application/json"}
        request = urllib.request.Request(f"{API}/repos/{self.name}/{path}", body, headers, method=method)
        answer = call(request)
        return json.loads(answer) if answer else None

    def releases(self, tag: str) -> list[dict]:
        """Returns the releases of a tag: the published one, and drafts that an earlier run left.

        GitHub answers a request for one tag without its drafts, so this reads the whole list.
        """
        found, page = [], 1
        while releases := self.api("GET", f"releases?per_page=100&page={page}"):
            found += [release for release in releases if release["tag_name"] == tag]
            page += 1
        return found

    def is_published(self, tag: str) -> bool:
        """Reports whether a tag has a published release."""
        return any(not release["draft"] for release in self.releases(tag))

    def publish(self, tag: str, title: str, notes: str, folder: Path, latest: bool, prerelease: bool) -> None:
        """Publishes the files of a folder as the release of a tag, after it threw away older drafts."""
        for release in self.releases(tag):
            if not release["draft"]:
                raise StopError(f"{tag} is published already")
            self.api("DELETE", f"releases/{release['id']}")

        draft = {"tag_name": tag, "target_commitish": "main", "name": title, "body": notes}
        release = self.api("POST", "releases", draft | {"draft": True, "prerelease": prerelease})
        for path in sorted(folder.iterdir()):
            self.upload(release["id"], path)

        # GitHub shows the newest release as the latest one unless it is told.
        final = {"draft": False, "make_latest": "true" if latest else "false"}
        print("published", self.api("PATCH", f"releases/{release['id']}", final)["html_url"])

    def upload(self, release: int, path: Path) -> None:
        """Uploads a file to a draft, and compares the checksum of what GitHub received."""
        address = f"{UPLOADS}/repos/{self.name}/releases/{release}/assets?name={urllib.parse.quote(path.name)}"
        answer = json.loads(call_with_file(address, "POST", token(), path))
        if answer["digest"] != f"sha256:{sha256(path)}":
            raise StopError(f"GitHub has another {path.name} than we sent; the draft stays unpublished")
        print(f"uploaded {path.name} ({path.stat().st_size / 1e6:.1f} MB)", flush=True)

    def check_author(self) -> None:
        """Stops when Git would commit to this repository with a real email address: the commit is public and stays.

        Git can choose the author by the repository's address, so this asks it in one that has it.
        """
        with tempfile.TemporaryDirectory() as folder:
            run("git", "init", "--quiet", folder)
            run("git", "remote", "add", "origin", f"{WEB}/{self.name}.git", cwd=Path(folder))
            for who in ("GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"):
                person = run("git", "var", who, cwd=Path(folder))
                if "@users.noreply.github.com>" not in person:
                    raise StopError(
                        f"Git would commit to {self.name} with a real email address: "
                        "set git.user to your noreply address of GitHub"
                    )

    def clone(self, folder: Path) -> None:
        """Clones the repository, on main also when it is empty."""
        run("git", "clone", "--quiet", f"{WEB}/{self.name}.git", folder)
        run("git", "symbolic-ref", "HEAD", "refs/heads/main", cwd=folder)
