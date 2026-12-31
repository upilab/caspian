"""Tests publish.py with whole runs, against servers that play GitLab and GitHub.

A copy of the scripts gets the addresses of these servers, a key of its own and
a component_source.py that downloads nothing. The repositories are folders.
"""

import base64
import hashlib
import io
import json
import os
import shutil
import subprocess
import tarfile
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

from .fake_servers import COMPONENTS, MAIN, TEST, TEST_COMPONENTS, TOKENS, Servers, write_public_key

SCRIPTS = Path(__file__).resolve().parent.parent
TOOLS = ("git", "openssl", "gzip")
NOREPLY = "1+jane@users.noreply.github.com"
# STUB takes the place of the function that downloads a component's source.
STUB = """

def collect(component, file, out):
    (out / f"{component}-licenses.txt").write_text(f"licenses of {component}")
"""


@unittest.skipUnless(all(shutil.which(tool) for tool in TOOLS), f"needs {', '.join(TOOLS)}")
class PublishTest(unittest.TestCase):
    """Whole runs of the script."""

    def setUp(self):
        folder = TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = Path(folder.name)
        self.servers = Servers()
        self.addCleanup(self.servers.server.shutdown)
        for repository in self.servers.releases:
            self.run_checked("git", "init", "-q", "--bare", "-b", "main", self.folder / f"{repository}.git")
        self.key = self.folder / "key.pem"
        self.run_checked("openssl", "genpkey", "-algorithm", "ed25519", "-out", self.key)
        scripts = self.folder / "scripts"
        shutil.copytree(SCRIPTS, scripts, ignore=shutil.ignore_patterns("__pycache__", "tests"))
        self.servers.redirect_scripts(scripts, self.folder)
        write_public_key(self.key, scripts.parent)
        with (scripts / "caspian_release" / "sources.py").open("a") as collector:
            collector.write(STUB)
        self.script = scripts / "publish.py"
        self.release("0.2.0")

    def run_checked(self, *command) -> str:
        """Runs a command that must succeed; returns its output."""
        return subprocess.run([str(c) for c in command], check=True, capture_output=True, text=True).stdout.strip()

    def release(self, version: str, source: str = "source") -> None:
        """Puts a signed release and its component in GitLab."""
        kernel = b"the kernel"
        component = {"name": "kernel", "version": "7.2-1", "file": "vmlinux"}
        component |= {"download": "vmlinux.gz", "sha256": hashlib.sha256(kernel).hexdigest()}
        initramfs = {"name": "initramfs", "version": version, "file": "initramfs.cpio.gz", "sha256": "0" * 64}
        compressed = subprocess.run(["gzip", "-c"], input=kernel, check=True, capture_output=True).stdout
        self.servers.packages["caspian-kernel/7.2-1/vmlinux.gz"] = compressed
        archive = io.BytesIO()
        with tarfile.open(fileobj=archive, mode="w:gz") as tar:
            for name, text in {
                "README.md": f"{source} of {version}",
                ".gitignore": "example\n",
                "example": "x",
            }.items():
                info = tarfile.TarInfo(f"./{name}")
                info.size = len(text)
                tar.addfile(info, io.BytesIO(text.encode()))
        files = {
            "VERSION": f"{version}\n".encode(),
            "CHANGES.md": b"### Added\n- A test.\n",
            "caspian-linux-amd64": b"the program",
            "manifest.json": json.dumps({"version": version, "components": [component, initramfs]}).encode(),
            f"caspian-{version}-source.tar.gz": archive.getvalue(),
        }
        self.sign(version, files)

    def sign(self, version: str, files: dict[str, bytes]) -> None:
        """Signs the checksums of files and puts all in GitLab."""
        sums = "".join(f"{hashlib.sha256(data).hexdigest()}  {name}\n" for name, data in files.items()).encode()
        (self.folder / "sums").write_bytes(sums)
        command = ["openssl", "pkeyutl", "-sign", "-rawin", "-inkey", self.key, "-in", self.folder / "sums"]
        signature = subprocess.run(command, check=True, capture_output=True).stdout
        for name, data in (files | {"SHA256SUMS": sums, "SHA256SUMS.sig": base64.b64encode(signature)}).items():
            self.servers.packages[f"caspian/{version}/{name}"] = data

    def publish(self, *args: str, email: str = NOREPLY) -> tuple[int, str]:
        """Runs the script; returns its exit code and output."""
        environment = {"PATH": os.environ["PATH"], "HOME": str(self.folder), "TMPDIR": str(self.folder)}
        environment |= TOKENS | {"GIT_CONFIG_NOSYSTEM": "1", "PYTHONDONTWRITEBYTECODE": "1"}
        for role in ("AUTHOR", "COMMITTER"):
            environment |= {f"GIT_{role}_NAME": "Jane", f"GIT_{role}_EMAIL": email}
        result = subprocess.run([self.script, *args], env=environment, capture_output=True, text=True)
        return result.returncode, result.stdout + result.stderr

    def git(self, repository: str, *args: str) -> str:
        """Runs Git in a repository of the fake GitHub."""
        return self.run_checked("git", "-C", self.folder / f"{repository}.git", *args)

    def published(self, repository: str) -> dict[str, dict]:
        """Returns the published releases of a repository by tag."""
        return {r["tag_name"]: r for r in self.servers.releases[repository] if not r["draft"]}

    def assert_nothing_published(self):
        """Fails when GitHub has a release, a commit or a tag of Caspian."""
        self.assertEqual(self.published(MAIN), {})
        self.assertEqual(self.git(MAIN, "for-each-ref"), "")

    def test_two_releases(self):
        code, output = self.publish("v0.2.0")
        self.assertEqual(code, 0, output)
        kernel, caspian = self.published(COMPONENTS)["kernel-7.2-1"], self.published(MAIN)["v0.2.0"]
        self.assertEqual(sorted(kernel["assets"]), ["kernel-licenses.txt", "vmlinux.gz"])
        self.assertEqual(kernel["make_latest"], "false")
        self.assertEqual(caspian["make_latest"], "true")
        self.assertIn("### Added\n- A test.", caspian["body"])
        for name in ("caspian-linux-amd64", "VERSION", "SHA256SUMS", "SHA256SUMS.sig"):
            self.assertEqual(caspian["assets"][name], self.servers.packages[f"caspian/0.2.0/{name}"])
        self.assertEqual(self.git(MAIN, "show", "v0.2.0:README.md"), "source of 0.2.0")
        self.assertEqual(self.git(MAIN, "show", "v0.2.0:example"), "x", "a file that .gitignore names")
        # The next one is a commit on top, and its component is there already.
        self.release("0.3.0")
        code, output = self.publish("v0.3.0")
        self.assertEqual(code, 0, output)
        self.assertIn("kernel-7.2-1: on GitHub already", output)
        self.assertEqual(len(self.servers.releases[COMPONENTS]), 1)
        self.assertEqual(
            self.git(MAIN, "log", "--format=%s by %ae", "main").split("\n"),
            [f"Caspian 0.3.0 by {NOREPLY}", f"Caspian 0.2.0 by {NOREPLY}"],
        )
        self.assertEqual(self.git(MAIN, "log", "-1", "--format=%b", "main"), "### Added\n- A test.")
        self.assertEqual(self.git(MAIN, "for-each-ref", "--format=%(taggeremail)", "refs/tags/v0.3.0"), f"<{NOREPLY}>")
        code, output = self.publish("v0.3.0")
        self.assertNotEqual(code, 0)
        self.assertIn("is on GitHub already", output)

    def test_it_continues_after_a_failed_upload(self):
        self.servers.broken = "caspian-linux-amd64"
        code, output = self.publish("v0.2.0")
        self.assertNotEqual(code, 0)
        self.assertIn("the draft stays unpublished", output)
        self.assertEqual(self.published(MAIN), {})
        self.servers.broken = ""
        code, output = self.publish("v0.2.0")
        self.assertEqual(code, 0, output)
        self.assertEqual([r["draft"] for r in self.servers.releases[MAIN]], [False], "the first draft is gone")
        self.assertEqual(self.git(MAIN, "rev-list", "--count", "main"), "1")

    def test_it_refuses_a_tag_with_another_source(self):
        self.servers.broken = "caspian-linux-amd64"
        self.publish("v0.2.0")
        self.servers.broken = ""
        self.release("0.2.0", source="another source")
        code, output = self.publish("v0.2.0")
        self.assertNotEqual(code, 0)
        self.assertIn("with another source", output)

    def test_it_refuses_files_that_are_not_ours(self):
        packages = dict(self.servers.packages)
        other = dict(packages)
        self.release("0.1.0")
        for change, message in (
            ({"caspian/0.2.0/caspian-linux-amd64": b"evil"}, "caspian-linux-amd64 does not match its checksum"),
            ({"caspian/0.2.0/SHA256SUMS": b"0" * 64 + b"  VERSION\n"}, "the signature is not from the key"),
            (
                {"caspian-kernel/7.2-1/vmlinux.gz": packages["caspian-kernel/7.2-1/vmlinux.gz"][:-9]},
                "vmlinux.gz is broken",
            ),
            (
                {k.replace("0.1.0", "0.2.0", 1): v for k, v in self.servers.packages.items() if "/0.1.0/" in k},
                "these are the files of 0.1.0",
            ),
        ):
            with self.subTest(message):
                self.servers.packages = other | change
                code, output = self.publish("v0.2.0")
                self.assertNotEqual(code, 0, output)
                self.assertIn(message, output)
                self.assert_nothing_published()

    def test_it_refuses_a_real_email_address(self):
        code, output = self.publish("v0.2.0", email="jane@example.org")
        self.assertNotEqual(code, 0)
        self.assertIn("real email address", output)
        self.assert_nothing_published()
        self.assertEqual(self.git(COMPONENTS, "for-each-ref"), "")

    def test_a_failed_list_is_not_an_empty_list(self):
        self.servers.fail_lists = True
        code, output = self.publish("v0.2.0")
        self.assertNotEqual(code, 0, output)
        self.assert_nothing_published()
        self.assertEqual(self.servers.releases[COMPONENTS], [])

    def test_the_token_stays_with_gitlab(self):
        self.servers.redirects = True
        code, output = self.publish("v0.2.0")
        self.assertEqual(code, 0, output)
        self.assertEqual(self.servers.tokens_seen_by_storage, [])

    def test_check_publishes_nothing(self):
        code, output = self.publish("--check", "v0.2.0")
        self.assertEqual((code, output), (0, ""))
        self.assert_nothing_published()
        self.assertEqual(self.git(COMPONENTS, "for-each-ref"), "")
        self.assertNotEqual(self.publish("--check", "v0.2.0", email="jane@example.org")[0], 0)

    def test_a_pre_release_goes_only_to_a_rehearsal(self):
        self.release("0.3.0-rc.1")
        for to in ([], ["--to", MAIN], ["--to", "UpiLab/Caspian"], ["--to", COMPONENTS]):
            code, output = self.publish("v0.3.0-rc.1", *to)
            self.assertNotEqual(code, 0, to)
            self.assertIn("stays in GitLab", output)
        code, output = self.publish("v0.3.0-rc.1", "--to", TEST)
        self.assertEqual(code, 0, output)
        self.assertEqual(list(self.published(TEST)), ["v0.3.0-rc.1"])
        self.assertEqual(list(self.published(TEST_COMPONENTS)), ["kernel-7.2-1"])
        self.assertTrue(self.published(TEST)["v0.3.0-rc.1"]["prerelease"])
        self.assertEqual(self.published(TEST)["v0.3.0-rc.1"]["make_latest"], "false")
        for name in ("v0.3.0-rc.1", "main"):
            self.assertEqual(self.git(TEST, "show", f"{name}:README.md"), "source of 0.3.0-rc.1")
        self.assert_nothing_published()
        self.assertEqual((self.git(COMPONENTS, "for-each-ref"), self.servers.releases[COMPONENTS]), ("", []))

    def test_wrong_command_lines(self):
        for args, message in (
            ([], "required: version"),
            (["0.2.0"], "name a version"),
            (["v0.2"], "name a version"),
            (["v0.2.0; id"], "name a version"),
            (["v0.2.0", "v0.3.0"], "unrecognized arguments: v0.3.0"),
            (["--to", "x", "v0.2.0"], "--to needs"),
            (["v0.2.0", "--to"], "expected one argument"),
            (["--dry-run", "v0.2.0"], "unrecognized arguments: --dry-run"),
        ):
            code, output = self.publish(*args)
            self.assertEqual(code, 2, args)
            self.assertIn(message, output)
        code, output = self.publish("--help")
        self.assertEqual(code, 0)
        self.assertIn("usage: publish.py", output)
        self.assert_nothing_published()


if __name__ == "__main__":
    unittest.main()
