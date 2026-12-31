"""Servers that play GitLab and GitHub, for the tests of release.py and publish.py."""

import base64
import hashlib
import json
import re
import subprocess
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

MAIN, COMPONENTS = "upilab/caspian", "upilab/caspian-components"
# The repositories of a rehearsal.
TEST, TEST_COMPONENTS = "upilab/caspian-test", "upilab/caspian-test-components"
PACKAGES = "/gitlab/packages/generic/"
# TOKENS is what the servers accept.
TOKENS = {"GITLAB_TOKEN": "gitlab-test", "GITHUB_TOKEN": "github-test"}


def write_public_key(key: Path, repo: Path) -> None:
    """Writes the public half of a key where a repository has it for the program."""
    command = ["openssl", "pkey", "-in", str(key), "-pubout", "-outform", "DER"]
    der = subprocess.run(command, check=True, capture_output=True).stdout
    path = repo / "internal" / "selfupdate" / "release-key.pub"
    path.parent.mkdir(parents=True)
    path.write_text(base64.b64encode(der[-32:]).decode() + "\n")


class Servers:
    """GitLab's packages and releases, and GitHub's releases, in memory."""

    def __init__(self):
        self.packages: dict[str, bytes] = {}
        self.releases: dict[str, list[dict]] = {MAIN: [], COMPONENTS: [], TEST: [], TEST_COMPONENTS: []}
        self.broken = ""  # an upload of this name arrives changed
        self.gitlab_releases: list[dict] = []
        self.fail_lists = False
        self.fail_gitlab_releases = False
        self.redirects = False  # GitLab sends downloads to a storage on another host
        self.tokens_seen_by_storage: list[str] = []
        outer = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def answer(self, code: int, body: bytes = b""):
                self.send_response(code)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def handle_request(self):
                body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
                if self.path.startswith("/storage/"):
                    tokens = [self.headers[name] for name in ("PRIVATE-TOKEN", "Authorization") if self.headers[name]]
                    outer.tokens_seen_by_storage += tokens
                    return self.answer(200, outer.packages[self.path.removeprefix("/storage/")])
                if self.path.startswith(PACKAGES) and outer.redirects:
                    self.send_response(302)
                    address = outer.address.replace("127.0.0.1", "localhost")
                    self.send_header("Location", address + self.path.replace(PACKAGES, "/storage/", 1))
                    self.send_header("Content-Length", "0")
                    return self.end_headers()
                if self.path == "/gitlab/releases":
                    if outer.fail_gitlab_releases:
                        return self.answer(500)
                    outer.gitlab_releases.append(json.loads(body))
                    return self.answer(201)
                if self.path.startswith("/gitlab/") and self.command == "PUT":
                    outer.packages[self.path.removeprefix(PACKAGES)] = body
                    return self.answer(201 if self.headers.get("PRIVATE-TOKEN") == "gitlab-test" else 401)
                if self.path.startswith("/gitlab/"):
                    data = outer.packages.get(self.path.removeprefix(PACKAGES))
                    known = self.headers.get("PRIVATE-TOKEN") == "gitlab-test"
                    return self.answer(200, data) if known and data is not None else self.answer(404)
                if self.headers.get("Authorization") != "Bearer github-test":
                    return self.answer(401)
                code, result = outer.github(self.command, self.path, body)
                # The files stay here: an answer never holds their bytes.
                return self.answer(code, json.dumps(result, default=lambda _: None).encode())

            do_GET = do_POST = do_PUT = do_PATCH = do_DELETE = handle_request

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.address = f"http://127.0.0.1:{self.server.server_port}"
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def github(self, method: str, path: str, body: bytes) -> tuple[int, object]:
        """Answers as GitHub's API does, for the calls that the script makes."""
        match = re.fullmatch(r"/repos/([^/]+/[^/?]+)/releases(?:/(\d+))?(/assets)?(?:\?(.*))?", path)
        repository, number, assets, query = match.groups()
        releases = self.releases[repository]
        if method == "GET":
            page = int(re.search(r"page=(\d+)$", query)[1])
            return (500, {}) if self.fail_lists else (200, releases[(page - 1) * 100 : page * 100])
        if method == "POST" and not assets:
            number = 1 + sum(len(r) for r in self.releases.values()) + len(body)
            releases.append(json.loads(body) | {"id": number, "assets": {}, "html_url": f"{repository}/{number}"})
            return 201, releases[-1]
        release = next(r for r in releases if r["id"] == int(number))
        if method == "DELETE":
            releases.remove(release)
        elif method == "PATCH":
            release |= json.loads(body)
        else:
            name = query.removeprefix("name=")
            data = b"changed" if name == self.broken else body
            release["assets"][name] = data
            return 201, {"digest": "sha256:" + hashlib.sha256(data).hexdigest()}
        return 200, release

    def redirect_scripts(self, scripts: Path, repositories: Path) -> None:
        """Changes the addresses in a copy of the scripts to these servers, and GitHub's repositories to folders."""
        for name, addresses in {
            "gitlab.py": {"API": f"{self.address}/gitlab"},
            "github.py": {"WEB": str(repositories), "API": self.address, "UPLOADS": self.address},
        }.items():
            path = scripts / "caspian_release" / name
            text = path.read_text()
            for constant, address in addresses.items():
                text, count = re.subn(rf'^{constant} = "[^"]*"$', f'{constant} = "{address}"', text, flags=re.MULTILINE)
                assert count == 1, constant
            path.write_text(text)
