"""The changes since the last release, and the version that they ask for.

The section "Unreleased" at the top of CHANGELOG.md collects the changes.
Every merge request that a user notices adds its line there.
"""

import re
import sys
from pathlib import Path

from .common import REPO, StopError

CHANGELOG = REPO / "CHANGELOG.md"
# UNRELEASED matches the heading and the text up to the next version, or to the end.
UNRELEASED = re.compile(r"^## Unreleased\n(.*?)(?=^## |\Z)", re.MULTILINE | re.DOTALL)
# Only stable tags count toward the next base version.
STABLE = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)")
SECTIONS = {
    "### Added": "minor",
    "### Changed": "patch",
    "### Deprecated": "minor",
    "### Removed": "major",
    "### Fixed": "patch",
    "### Security": "patch",
}


def unreleased(changelog: str) -> str:
    """Returns the text of the section "Unreleased", without its heading."""
    found = UNRELEASED.search(changelog)
    if not found:
        raise StopError('CHANGELOG.md has no section "## Unreleased"')
    return found[1].strip()


def released(changelog: str, version: str, date: str) -> str:
    """Returns the changelog with "Unreleased" as this version, below a new empty section."""
    text = unreleased(changelog)
    if not text:
        raise StopError("CHANGELOG.md has no changes under Unreleased, so there is nothing to release")
    if re.search(rf"^## {re.escape(version)}(\s|$)", changelog, re.MULTILINE):
        raise StopError(f"CHANGELOG.md has a section for {version} already")
    section = f"## Unreleased\n\n## {version} ({date})\n\n{text}\n\n"
    return UNRELEASED.sub(lambda _: section, changelog, count=1).rstrip() + "\n"


def recommended_bump(notes: str) -> str:
    """Checks the form of the changes, and returns the largest bump that they call for."""
    bumps = set()
    has_entry = False
    in_entry = False
    for number, line in enumerate(notes.splitlines(), start=1):
        if line in SECTIONS:
            bumps.add(SECTIONS[line])
            in_entry = False
            continue
        if not line:
            continue
        if line.startswith("- ") and line[2:].strip():
            if not bumps:
                raise StopError(f"CHANGELOG.md, line {number} of Unreleased: entry before a ### section")
            has_entry = in_entry = True
        elif not (in_entry and line.startswith("  ")):
            raise StopError(
                f"CHANGELOG.md, line {number} of Unreleased: expected a ### section, a - entry or its indented text"
            )
        if "BREAKING" in line:
            bumps.add("major")
    if not has_entry:
        raise StopError("CHANGELOG.md has no changes under Unreleased, so there is nothing to release")
    return next(bump for bump in ("major", "minor", "patch") if bump in bumps)


def select_version(notes: str, tags: list[str], bump: str = "", requested: str = "") -> str:
    """Applies the recommendation unless the developer chooses a bump or an exact version."""
    needs = recommended_bump(notes)
    releases = [tuple(map(int, match.groups())) for tag in tags if (match := STABLE.fullmatch(tag))]
    latest = max(releases, default=(0, 0, 0))
    major, minor, patch = latest
    versions = {
        "patch": (major, minor, patch + 1),
        "minor": (major, minor + 1, 0),
        "major": (major + 1, 0, 0),
    }
    if requested:
        match = STABLE.fullmatch("v" + requested)
        if not match or bump:
            raise StopError("supply a version such as 0.1.1 without a bump")
        version = tuple(map(int, match.groups()))
        if releases and version <= latest:
            raise StopError(f"{requested} must be newer than {major}.{minor}.{patch}")
        if version < versions[needs]:
            suggested = ".".join(map(str, versions[needs]))
            print(f"warning: the changes suggest {suggested} ({needs}). Using --version {requested}.", file=sys.stderr)
        return requested
    if bump and (bump not in versions or versions[bump] < versions[needs]):
        raise StopError(f"the changes need a {needs} release, not {bump}")
    return ".".join(map(str, versions[bump or needs]))


def prerelease(base: str, label: str, tags: list[str], folder: Path) -> str:
    """Counts both tags and local builds so two builds never share a version."""
    prefix = f"{base}-{label}."
    numbers = [tag.removeprefix("v" + prefix) for tag in tags if tag.startswith("v" + prefix)]
    numbers.extend(path.name.removeprefix(prefix) for path in folder.glob(prefix + "*"))
    last = max((int(n) for n in numbers if re.fullmatch("[0-9]+", n)), default=0)
    return prefix + str(last + 1)
