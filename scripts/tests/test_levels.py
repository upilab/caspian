"""Tests that the code of a release keeps its levels: each file uses only files of the levels below it."""

import ast
import unittest
from pathlib import Path

SCRIPTS = Path(__file__).resolve().parent.parent
PACKAGE = "caspian_release"
# LEVELS starts at the bottom, as the docstring of the package describes them.
LEVELS = (
    ("common",),
    ("web",),
    ("gitlab", "github"),
    ("changelog", "components", "sources", "signature"),
    ("building", "publishing"),
)


def used(path: Path) -> set[str]:
    """Returns the modules of the package, and the scripts, that a file imports."""
    found = set()
    for node in ast.walk(ast.parse(path.read_text())):
        if isinstance(node, ast.Import):
            found |= {alias.name.split(".")[0] for alias in node.names}
        elif isinstance(node, ast.ImportFrom):
            module = (node.module or "").removeprefix(PACKAGE).lstrip(".")
            is_ours = node.level or (node.module or "").split(".")[0] == PACKAGE
            found |= {module} if module or not is_ours else {alias.name for alias in node.names}
    return found


class LevelsTest(unittest.TestCase):
    """The order of the files."""

    def test_every_file_has_a_level(self):
        files = {path.stem for path in (SCRIPTS / PACKAGE).glob("*.py")} - {"__init__"}
        self.assertEqual(files, {name for level in LEVELS for name in level})
        self.assertEqual([p.name for p in (SCRIPTS / PACKAGE).iterdir() if p.suffix != ".py" and p.is_file()], [])

    def test_a_file_uses_only_lower_levels(self):
        for number, level in enumerate(LEVELS):
            not_below = {name for upper in LEVELS[number:] for name in upper}
            for name in level:
                wrong = used(SCRIPTS / PACKAGE / f"{name}.py") & not_below
                self.assertEqual(wrong, set(), f"{name}.py uses a file that is not below it")

    def test_a_script_uses_no_other_script(self):
        scripts = {path.stem for path in SCRIPTS.glob("*.py")}
        for path in SCRIPTS.glob("*.py"):
            self.assertEqual(used(path) & scripts, set(), f"{path.name} uses another script")


if __name__ == "__main__":
    unittest.main()
