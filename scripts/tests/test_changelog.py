"""Tests what a release reads from CHANGELOG.md and writes to it, and the version that it chooses.

Nothing is built, tagged or sent.
"""

import unittest
from contextlib import redirect_stderr
from io import StringIO
from pathlib import Path
from tempfile import TemporaryDirectory

from caspian_release.changelog import CHANGELOG, prerelease, recommended_bump, released, select_version, unreleased
from caspian_release.common import StopError

FIRST = "# Changelog\n\nIntroduction.\n\n## Unreleased\n\n### Added\n- One.\n"
SECOND = "# Changelog\n\n## Unreleased\n\n### Fixed\n- Two.\n\n## 0.2.0 (2027-01-05)\n\n### Added\n- One.\n"


class ChangelogTest(unittest.TestCase):
    """The section "Unreleased", and what a release makes of it."""

    def test_unreleased(self):
        self.assertEqual(unreleased(FIRST), "### Added\n- One.")
        self.assertEqual(unreleased(SECOND), "### Fixed\n- Two.")

    def test_release(self):
        want = "# Changelog\n\nIntroduction.\n\n## Unreleased\n\n## 0.2.0 (2027-01-05)\n\n### Added\n- One.\n"
        self.assertEqual(released(FIRST, "0.2.0", "2027-01-05"), want)
        self.assertEqual(unreleased(want), "")
        both = released(SECOND, "0.2.1", "2027-01-06")
        self.assertIn("## Unreleased\n\n## 0.2.1 (2027-01-06)\n\n### Fixed\n- Two.\n\n## 0.2.0 (2027-01-05)\n", both)

    def test_what_a_release_refuses(self):
        for changelog, version in (
            ("# Changelog\n", "0.3.0"),
            (released(FIRST, "0.2.0", "2027-01-05"), "0.3.0"),
            (SECOND, "0.2.0"),
        ):
            with self.assertRaises(StopError):
                released(changelog, version, "2027-01-06")

    def test_ours(self):
        """The changes of our own changelog have the form that selects a version."""
        text = unreleased(CHANGELOG.read_text(encoding="utf-8"))
        if text:
            self.assertIn(recommended_bump(text), ("major", "minor", "patch"))


FIX = "### Fixed\n- Fix a bug."
FEATURE = "### Added\n- Add a command."
BREAKING = "### Changed\n- BREAKING Change the configuration format."


class VersionsTest(unittest.TestCase):
    """Checks how the changes decide the next version."""

    def test_inference(self) -> None:
        """The strongest change wins regardless of section order."""
        for notes, expected in (
            (FIX, "0.1.1"),
            ("### Changed\n- Update a message.\n### Security\n- Update a dependency.", "0.1.1"),
            (FEATURE + "\n" + FIX, "0.2.0"),
            ("### Deprecated\n- Deprecate a command.", "0.2.0"),
            ("### Removed\n- Remove a command.\n" + FEATURE, "1.0.0"),
            (BREAKING + "\n" + FEATURE, "1.0.0"),
            (FIX + "\n  BREAKING Change the output.", "1.0.0"),
        ):
            with self.subTest(notes=notes):
                self.assertEqual(select_version(notes, ["v0.1.0"]), expected)

    def test_stable_tags(self) -> None:
        """Compare numbers and skip unrelated tags and pre-releases."""
        tags = ["v1.0.0-rc.2", "other-60.1", "v2.0", "version"]
        self.assertEqual(select_version(FIX, tags), "0.0.1")
        self.assertEqual(select_version(FIX, [*tags, "v0.10.2", "v0.9.9"]), "0.10.3")

    def test_override(self) -> None:
        """A lower version than recommended warns on stderr and keeps the requested number."""
        warning = StringIO()
        with redirect_stderr(warning):
            version = select_version(BREAKING, ["v0.1.0"], requested="0.1.1")
        self.assertEqual(version, "0.1.1")
        self.assertIn("1.0.0", warning.getvalue())
        self.assertIn("0.1.1", warning.getvalue())

    def test_larger_version(self) -> None:
        """A version above the recommendation needs no warning."""
        warning = StringIO()
        with redirect_stderr(warning):
            self.assertEqual(select_version(FIX, ["v0.1.9"], requested="0.1.12"), "0.1.12")
        self.assertEqual(warning.getvalue(), "")

    def test_invalid_versions(self) -> None:
        """An override still requires a new stable version."""
        for version in ("0.1.10", "0.1.9", "v0.2.0", "0.02.0", "1.0", "1.0.0-beta.1", "../1.0.0"):
            with self.subTest(version=version), self.assertRaises(StopError):
                select_version(FIX, ["v0.1.10"], requested=version)

    def test_invalid_notes(self) -> None:
        """Explicit versions still require valid release notes."""
        for notes in ("", "### Fixed", "- No section", "### Other\n- Unknown", "### Added\n- ", FIX + "\nbad line"):
            with self.subTest(notes=notes), self.assertRaises(StopError):
                select_version(notes, ["v0.1.0"], requested="0.1.1")

    def test_explicit_bumps(self) -> None:
        """Existing callers can still ask for a larger bump but cannot lower it."""
        self.assertEqual(select_version(FIX, ["v0.1.0"], bump="minor"), "0.2.0")
        self.assertEqual(select_version(FEATURE, ["v0.1.0"], bump="major"), "1.0.0")
        with self.assertRaises(StopError):
            select_version(FEATURE, ["v0.1.0"], bump="patch")
        with self.assertRaises(StopError):
            select_version(BREAKING, ["v0.1.0"], bump="minor")

    def test_prereleases(self) -> None:
        """Count tags and local builds only for the chosen version and label."""
        tags = ["v0.1.1-beta.9", "v0.1.1-beta.10", "v0.1.1-local.1", "v0.1.2-local.9"]
        with TemporaryDirectory() as directory:
            folder = Path(directory)
            (folder / "0.1.1-local.2").mkdir()
            self.assertEqual(prerelease("0.1.1", "local", tags, folder), "0.1.1-local.3")
            self.assertEqual(prerelease("0.1.1", "beta", tags, folder), "0.1.1-beta.11")
            self.assertEqual(prerelease("0.1.1", "rc", tags, folder), "0.1.1-rc.1")


if __name__ == "__main__":
    unittest.main()
