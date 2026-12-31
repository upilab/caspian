"""Tests release.py with whole runs, against servers that play GitLab and GitHub.

A small repository of its own has a copy of the scripts. Only the build is
replaced: it writes small files at once. Everything else is real: the commits,
the tags, the signature and both publications.
"""

import os
import shutil
import subprocess
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

from .fake_servers import COMPONENTS, MAIN, TOKENS, Servers, write_public_key

SCRIPTS = Path(__file__).resolve().parent.parent
NOREPLY = "1+jane@users.noreply.github.com"
CHANGELOG = "# Changelog\n\n## Unreleased\n\n### Added\n\n- A test.\n\n## 0.1.1 (2026-12-22)\n\n### Fixed\n\n- Old.\n"
# BUILD takes the place of the functions that need a compiler.
BUILD = """

def check_tools(rebuilt, more=()):
    pass


def build(version, parts):
    folder = WORK / version / "release"
    folder.mkdir(parents=True)
    (folder / "caspian-linux-amd64").write_text(f"the program {version}")
    (folder / "VERSION").write_text(version + "\\n")
    (folder / "manifest.json").write_text('{"components": []}')
    write_sums(folder)
    return folder
"""
PINNED = """

def pinned(rebuilt):
    return []
"""


@unittest.skipUnless(all(shutil.which(tool) for tool in ("git", "openssl", "debugfs", "tar")), "needs the tools")
class ReleaseTest(unittest.TestCase):
    """Whole runs of the script."""

    def setUp(self):
        folder = TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = Path(folder.name)
        self.servers = Servers()
        self.addCleanup(self.servers.server.shutdown)
        self.environment = os.environ | TOKENS | {"GIT_CONFIG_NOSYSTEM": "1", "PYTHONDONTWRITEBYTECODE": "1"}
        self.environment |= {"HOME": str(self.folder), "CASPIAN_RELEASE_KEY": str(self.folder / "key.pem")}
        for role in ("AUTHOR", "COMMITTER"):
            self.environment |= {f"GIT_{role}_NAME": "Jane", f"GIT_{role}_EMAIL": NOREPLY}
        for name in (MAIN, COMPONENTS, "origin"):
            self.run_checked("git", "init", "-q", "--bare", "-b", "main", self.folder / f"{name}.git")
        self.run_checked("git", "-C", self.folder / "origin.git", "config", "receive.advertisePushOptions", "true")
        self.repo = self.folder / "work"
        scripts = self.repo / "scripts"
        shutil.copytree(SCRIPTS, scripts, ignore=shutil.ignore_patterns("__pycache__", "tests", "README.md"))
        self.servers.redirect_scripts(scripts, self.folder)
        for name, stub in {"building.py": BUILD, "components.py": PINNED}.items():
            with (scripts / "caspian_release" / name).open("a") as file:
                file.write(stub)
        self.run_checked("openssl", "genpkey", "-algorithm", "ed25519", "-out", self.folder / "key.pem")
        write_public_key(self.folder / "key.pem", scripts.parent)
        (self.repo / "CHANGELOG.md").write_text(CHANGELOG)
        (self.repo / ".gitignore").write_text("/.release/\n")
        shutil.copyfile(SCRIPTS.parent / ".gitattributes", self.repo / ".gitattributes")
        for name in ("LICENSE", "NOTICE", "licenses/caspian.txt"):
            (self.repo / name).parent.mkdir(exist_ok=True)
            (self.repo / name).write_text(name)
        self.git("init", "-q", "-b", "main")
        self.git("remote", "add", "origin", self.folder / "origin.git")
        self.git("add", "-A")
        self.git("commit", "-q", "-m", "The state of main")
        self.git("tag", "v0.1.1")
        self.git("push", "-q", "origin", "main", "v0.1.1")
        self.before = self.git("rev-parse", "HEAD")

    def run_checked(self, *command) -> str:
        """Runs a command that must succeed; returns its output."""
        command = [str(part) for part in command]
        result = subprocess.run(command, check=True, capture_output=True, text=True, env=self.environment)
        return result.stdout.strip()

    def git(self, *args) -> str:
        """Runs Git in the working repository."""
        return self.run_checked("git", "-C", self.repo, *args)

    def on(self, name: str, *args) -> str:
        """Runs Git in a repository on a server."""
        return self.run_checked("git", "-C", self.folder / f"{name}.git", *args)

    def release(self, *args: str, answer: str = "", **changed: str) -> tuple[int, str]:
        """Runs release.py; returns its exit code and output."""
        script, environment = self.repo / "scripts" / "release.py", self.environment | changed
        result = subprocess.run([script, *args], env=environment, capture_output=True, text=True, input=answer)
        return result.returncode, result.stdout + result.stderr

    def assert_nothing_happened(self):
        """Fails when a run left a commit, a tag, a change or a file anywhere."""
        self.assertEqual(self.git("rev-parse", "HEAD"), self.before)
        self.assertEqual(self.git("status", "--porcelain"), "")
        self.assertEqual(self.on("origin", "rev-parse", "main"), self.before)
        for tags in (self.git("tag"), self.on("origin", "tag")):
            self.assertEqual(tags, "v0.1.1")
        self.assertEqual((self.servers.packages, self.servers.gitlab_releases), ({}, []))
        self.assertEqual(self.on(MAIN, "for-each-ref"), "")

    def test_a_release(self):
        code, output = self.release(answer="y\n")
        self.assertEqual(code, 0, output)
        self.assertIn("in GitLab and GitHub? [y/N]", output)
        changelog = self.on("origin", "show", "main:CHANGELOG.md")
        self.assertRegex(changelog, r"## Unreleased\n\n## 0\.2\.0 \(\d{4}-\d\d-\d\d\)\n\n### Added\n\n- A test\.")
        self.assertEqual(self.on("origin", "log", "-1", "--format=%s", "main"), "Release 0.2.0")
        self.assertEqual(self.on("origin", "rev-parse", "v0.2.0^{commit}"), self.on("origin", "rev-parse", "main"))
        self.assertEqual(
            self.on("origin", "tag", "-l", "--format=%(contents:body)", "v0.2.0"), "### Added\n\n- A test."
        )
        release = self.servers.gitlab_releases[0]
        self.assertEqual(release["tag_name"], "v0.2.0")
        self.assertIn("- A test.", release["description"])
        names = {link["name"] for link in release["assets"]["links"]}
        self.assertLess(
            {"caspian-linux-amd64", "caspian-0.2.0-source.tar.gz", "caspian-licenses.txt", "SHA256SUMS.sig"}, names
        )
        self.assertEqual(self.on(MAIN, "show", "v0.2.0:CHANGELOG.md"), changelog)
        assets = self.servers.releases[MAIN][0]["assets"]
        self.assertEqual(assets["caspian-linux-amd64"], b"the program 0.2.0")
        # The next one has no changes yet, and an old version cannot come again.
        for args in ([], ["--version", "0.2.0"]):
            code, output = self.release("--yes", *args)
            self.assertEqual(code, 1)
            self.assertIn("no changes under Unreleased", output)

    def test_a_pre_release_stays_in_gitlab(self):
        code, output = self.release("--pre", "rc", "--yes")
        self.assertEqual(code, 0, output)
        self.assertIn("caspian/0.2.0-rc.1/caspian-0.2.0-rc.1-linux-amd64.tar", self.servers.packages)
        self.assertEqual(self.on("origin", "tag"), "v0.1.1\nv0.2.0-rc.1")
        self.assertEqual(self.on("origin", "rev-parse", "main"), self.before)
        self.assertEqual(self.on(MAIN, "for-each-ref"), "")
        self.assertIn("Released Caspian 0.2.0-rc.2", self.release("--pre", "rc", "--yes")[1])

    def test_it_continues_after_a_failed_upload(self):
        self.servers.fail_gitlab_releases = True
        code, output = self.release("--yes")
        self.assertEqual(code, 1)
        self.assertIn("go on with: scripts/release.py --continue v0.2.0", output)
        self.assertEqual(self.on(MAIN, "for-each-ref"), "")
        self.servers.fail_gitlab_releases = False
        code, output = self.release("--continue", "v0.2.0")
        self.assertEqual(code, 0, output)
        self.assertEqual(self.servers.releases[MAIN][0]["assets"]["VERSION"], b"0.2.0\n")
        code, output = self.release("--continue", "v0.2.0")
        self.assertIn("is on GitHub already", output)
        # What was built is what is published: a changed file is refused.
        (self.repo / ".release" / "0.2.0" / "release" / "VERSION").write_text("evil")
        self.servers.releases[MAIN].clear()
        self.assertIn("VERSION does not match its checksum", self.release("--continue", "v0.2.0")[1])

    def test_what_stops_a_release_leaves_nothing(self):
        self.run_checked("openssl", "genpkey", "-algorithm", "ed25519", "-out", self.folder / "other.pem")
        for args, change, message in (
            ([], {}, "stopped"),
            (["--yes"], {"CASPIAN_RELEASE_KEY": "/nonexistent"}, "there is no release key"),
            (["--yes"], {"CASPIAN_RELEASE_KEY": str(self.folder / "other.pem")}, "is not from the key of"),
            (["--yes"], {"GITLAB_TOKEN": ""}, "GITLAB_TOKEN is not set"),
            (["--yes"], {"GITHUB_TOKEN": ""}, "GITHUB_TOKEN is not set"),
            (["--yes"], {"GIT_AUTHOR_EMAIL": "jane@example.org"}, "real email address"),
            (["--yes", "--version", "0.1.0"], {}, "must be newer than 0.1.1"),
            (["--continue", "v0.2.0"], {}, "go on where the release was built"),
        ):
            with self.subTest(message):
                code, output = self.release(*args, answer="n\n", **change)
                self.assertEqual(code, 1, output)
                self.assertIn(message, output)
                self.assert_nothing_happened()

    def test_a_refused_push_leaves_nothing(self):
        hook = self.folder / "origin.git" / "hooks" / "pre-receive"
        hook.write_text("#!/bin/sh\nexit 1\n")
        hook.chmod(0o755)
        code, output = self.release("--yes")
        self.assertEqual(code, 1)
        self.assertIn("stopped before anything was pushed", output)
        self.assert_nothing_happened()

    def test_only_from_main(self):
        self.git("checkout", "-q", "-b", "feature/x")
        self.assertIn("check out main first", self.release("--yes")[1])
        self.assertEqual(self.release("--pre", "rc", "--yes")[0], 0, "the commit is on main")
        self.git("commit", "-q", "--allow-empty", "-m", "Not reviewed")
        self.assertIn("this commit is not on main or develop", self.release("--pre", "rc", "--yes")[1])
        (self.repo / "new.txt").write_text("x")
        self.assertIn("uncommitted changes", self.release("--yes")[1])

    def test_wrong_command_lines(self):
        for args in (
            ["changes.md"],
            ["--version", "0.3.0", "--bump", "minor"],
            ["--bump", "huge"],
            ["--rebuild", "base"],
            ["--pre", "a-b"],
            ["--continue"],
            ["--continue", "0.2.0"],
            ["--continue", "v0.2.0", "--pre", "rc"],
        ):
            self.assertEqual(self.release(*args)[0], 2, args)
        self.assert_nothing_happened()


if __name__ == "__main__":
    unittest.main()
