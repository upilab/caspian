"""Tests what sources.py reads and writes, without downloading anything."""

import re
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

from caspian_release.common import StopError, run
from caspian_release.sources import (
    LICENSE,
    check_export,
    collect,
    export,
    source_packages,
    source_variables,
    write_sections,
)

STATUS = """\
Package: bash
Status: install ok installed
Version: 5.3-2ubuntu1

Package: libc6
Status: install ok installed
Source: glibc
Version: 2.43-1ubuntu1

Package: libc-bin
Status: install ok installed
Source: glibc
Version: 2.43-1ubuntu1

Package: libgcc-s1
Status: install ok installed
Source: gcc-16 (16-20260322-1ubuntu1)
Version: 16-20260322-1ubuntu1+b1
Description: a library
 Source: not a field

Package: gone
Status: deinstall ok config-files
Version: 1.0
"""


class ComponentSourceTest(unittest.TestCase):
    """The parts that need no network."""

    def test_source_packages(self):
        want = [("bash", "5.3-2ubuntu1"), ("gcc-16", "16-20260322-1ubuntu1"), ("glibc", "2.43-1ubuntu1")]
        self.assertEqual(source_packages(STATUS), want)

    def test_source_variables(self):
        kernel = source_variables("kernel")
        self.assertRegex(kernel["kernel_version"], r"^[0-9.]+$")
        for name in ("kernel_sha256", "base_sha256"):
            self.assertRegex(kernel[name], re.compile(r"^[0-9a-f]{64}$"))
        self.assertIn("version", source_variables("cloud-hypervisor"))

    def test_license_files(self):
        for name in ("LICENSE", "LICENSE-MIT", "license.txt", "COPYING", "NOTICE", "COPYRIGHT"):
            self.assertTrue(LICENSE.fullmatch(name), name)
        for name in ("src/license.rs", "README.md", "licenses/x"):
            self.assertFalse(LICENSE.fullmatch(name), name)

    def test_the_same_text_is_written_once(self):
        with TemporaryDirectory() as folder:
            path = Path(folder) / "licenses.txt"
            write_sections(path, [("a", "MIT\n"), ("b", "BSD"), ("c", "MIT")])
            text = path.read_text()
        self.assertEqual(text.count("MIT"), 1)
        self.assertIn("a\nc\n", text)

    def public_copy(self, page: str) -> list[str]:
        """Exports a small repository with this page and a private folder; returns the names of the files."""
        with TemporaryDirectory() as folder:
            repo = Path(folder) / "repo"
            (repo / "private").mkdir(parents=True)
            (repo / "private" / "plan.md").write_text("A plan.")
            (repo / "other.md").write_text("[Web](https://example.org) [Part](#part)")
            (repo / "page.md").write_text(page)
            (repo / ".gitattributes").write_text("# Private files.\n/private export-ignore\n*.md text\n")
            who = ("-c", "user.name=Jane", "-c", "user.email=jane@example.invalid")
            run("git", "init", "--quiet", cwd=repo)
            run("git", "add", "--all", cwd=repo)
            run("git", *who, "commit", "--quiet", "-m", "Everything", cwd=repo)
            export(Path(folder) / "copy", repo=repo)
            check_export(Path(folder) / "copy")
            return sorted(path.name for path in (Path(folder) / "copy").rglob("*") if path.is_file())

    def test_the_public_copy(self):
        self.assertEqual(self.public_copy("[Other](other.md#x)"), [".gitattributes", "other.md", "page.md"])

    def test_the_public_copy_refuses_what_a_reader_cannot_open(self):
        for page, message in (
            ("[Gone](gone.md)", "page.md links to gone.md"),
            ("See private/plan.md.", "page.md names private"),
        ):
            with self.subTest(page), self.assertRaisesRegex(StopError, message):
                self.public_copy(page)

    def test_a_component_without_licenses_is_refused(self):
        with self.assertRaises(StopError):
            collect("initramfs", Path("x"), Path("y"))


if __name__ == "__main__":
    unittest.main()
