"""Tests export.py with whole runs, in a small repository with a copy of the scripts."""

import shutil
import subprocess
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

SCRIPTS = Path(__file__).resolve().parent.parent


class ExportTest(unittest.TestCase):
    """Whole runs of the script."""

    def setUp(self):
        folder = TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.repo = Path(folder.name)
        shutil.copytree(SCRIPTS, self.repo / "scripts", ignore=shutil.ignore_patterns("__pycache__", "tests"))
        (self.repo / ".gitignore").write_text("/.export/\n__pycache__/\n")
        (self.repo / "plans_of_jane").mkdir()
        (self.repo / "plans_of_jane" / "plan.md").write_text("A plan.")
        self.git("init", "-q", "-b", "main")
        self.commit("page.md", "Old")
        self.git("tag", "v0.1.0")
        (self.repo / ".gitattributes").write_text("/plans_of_jane export-ignore\n")
        self.commit("page.md", "First")
        self.git("tag", "v0.2.0")
        self.commit("page.md", "Second")

    def git(self, *args: str) -> None:
        """Runs Git in the repository."""
        who = ("-c", "user.name=Jane", "-c", "user.email=jane@example.invalid")
        subprocess.run(["git", *who, *args], cwd=self.repo, check=True, capture_output=True)

    def commit(self, name: str, text: str) -> None:
        """Commits a file with this text, and every other change."""
        (self.repo / name).write_text(text)
        self.git("add", "--all")
        self.git("commit", "-q", "-m", text)

    def export(self, *args: str) -> tuple[int, str]:
        """Runs the script; returns its exit code and output."""
        command = [self.repo / "scripts" / "export.py", *args]
        result = subprocess.run(command, capture_output=True, text=True)
        return result.returncode, result.stdout + result.stderr

    def read(self, name: str) -> str:
        """Returns the page of an export."""
        return (self.repo / ".export" / name / "page.md").read_text()

    def test_a_release_and_the_last_commit(self):
        self.assertEqual(self.export("v0.2.0")[0], 0)
        code, output = self.export()
        self.assertEqual(code, 0, output)
        self.assertEqual((self.read("v0.2.0"), self.read("current")), ("First", "Second"))
        self.assertIn("compare: git diff --no-index .export/v0.2.0 .export/current", output)
        self.assertNotIn("note:", output)
        for name in ("v0.2.0", "current"):
            self.assertFalse((self.repo / ".export" / name / "plans_of_jane").exists())

    def test_it_replaces_the_last_export(self):
        self.export()
        (self.repo / ".export" / "current" / "gone.md").write_text("x")
        self.commit("page.md", "Third")
        (self.repo / "page.md").write_text("Not committed")
        self.assertIn("your uncommitted changes are not in it", self.export()[1])
        self.assertEqual(self.read("current"), "Third")
        self.assertFalse((self.repo / ".export" / "current" / "gone.md").exists())

    def test_a_release_before_the_private_files_were_marked(self):
        code, output = self.export("v0.1.0")
        self.assertEqual(code, 0, output)
        self.assertIn("v0.1.0 did not mark private files yet", output)

    def test_what_a_release_refuses(self):
        self.commit("page.md", "[Plan](plans_of_jane/plan.md)")
        code, output = self.export()
        self.assertEqual(code, 1)
        self.assertIn("page.md links to plans_of_jane/plan.md", output)
        self.assertEqual(self.read("current"), "[Plan](plans_of_jane/plan.md)")

    def test_wrong_tags(self):
        self.assertIn("there is no tag v0.3.0", self.export("v0.3.0")[1])
        for tag in ("main", "../x", "v0.2.0/..", "--output=x"):
            self.assertEqual(self.export(tag)[0], 2, tag)
        self.assertFalse((self.repo / ".export").exists())


if __name__ == "__main__":
    unittest.main()
