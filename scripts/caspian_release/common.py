"""Folders, commands and checksums, and how a script stops."""

import hashlib
import subprocess
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent.parent
# WORK holds builds and downloads; Git ignores it. A build has the folder WORK/<version>.
WORK = REPO / ".release"


class StopError(Exception):
    """A reason to stop, for the person who runs the script."""


def step(title: str) -> None:
    """Prints the title of a step."""
    print(f"\n== {title}", flush=True)


def run(*command: object, cwd: Path = REPO, env: dict[str, str] | None = None) -> str:
    """Runs a command that must succeed, and returns what it prints."""
    result = subprocess.run([str(part) for part in command], cwd=cwd, env=env, capture_output=True, text=True)
    if result.returncode != 0:
        what = " ".join(str(part) for part in command[:2])
        raise StopError(f"{what} failed: {(result.stderr or result.stdout).strip()}")
    return result.stdout.strip()


def succeeds(*command: object, cwd: Path = REPO) -> bool:
    """Reports whether a command succeeds, for a question such as "is there this tag"."""
    return subprocess.run([str(part) for part in command], cwd=cwd, capture_output=True).returncode == 0


def sha256(path: Path) -> str:
    """Returns the checksum of a file."""
    with path.open("rb") as file:
        return hashlib.file_digest(file, "sha256").hexdigest()
