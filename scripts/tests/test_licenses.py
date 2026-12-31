"""Tests that licenses/ has the license of everything in Caspian's programs."""

import shutil
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

from licenses import FOLDER, PROGRAMS, write


@unittest.skipUnless(shutil.which("go"), "needs Go")
class LicensesTest(unittest.TestCase):
    """The files, as a new run writes them."""

    def test_the_files_are_current(self):
        self.assertEqual({path.name for path in FOLDER.iterdir()}, set(PROGRAMS))
        with TemporaryDirectory() as folder:
            write(Path(folder))
            for name in PROGRAMS:
                same = (Path(folder) / name).read_text() == (FOLDER / name).read_text()
                self.assertTrue(same, f"licenses/{name} is not current: run scripts/licenses.py, and read what changed")

    def test_the_gpl_is_only_in_the_initramfs(self):
        self.assertIn("GNU GENERAL PUBLIC LICENSE", (FOLDER / "initramfs.txt").read_text())
        self.assertNotIn("GNU GENERAL PUBLIC LICENSE", (FOLDER / "caspian.txt").read_text())


if __name__ == "__main__":
    unittest.main()
