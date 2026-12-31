#!/usr/bin/env python3
"""Writes the source that becomes public into a folder, to read it before a release.

It is the export that a release publishes on GitHub: the files of a commit,
without those that the .gitattributes of that commit keeps private. Without a tag, it is the last
commit, in .export/current. With the tag of a release, it is the source of
that release, in .export/<tag>. So two folders show what a release changes:

    scripts/export.py v0.2.0
    scripts/export.py
    git diff --no-index .export/v0.2.0 .export/current

It publishes nothing, and needs only Git: no key and no token.
"""

import argparse
import re
import shutil
import sys

from caspian_release.common import REPO, StopError, run, succeeds
from caspian_release.sources import check_export, export

# EXPORTS holds the folders; Git ignores it.
EXPORTS = REPO / ".export"


def write(tag: str) -> None:
    """Writes the export of a tag, or of the last commit, in place of an older one."""
    if tag and not succeeds("git", "rev-parse", "--verify", "--quiet", f"refs/tags/{tag}"):
        raise StopError(f"there is no tag {tag} here; git fetch --tags gets new ones")

    name = tag or "current"
    folder, commit = EXPORTS / name, f"refs/tags/{tag}" if tag else "HEAD"
    shutil.rmtree(folder, ignore_errors=True)
    export(folder, commit)

    files = sum(path.is_file() for path in folder.rglob("*"))
    print(f".export/{name}: {files} files of commit {run('git', 'rev-parse', '--short', f'{commit}^{{commit}}')}")

    if tag:
        attributes = folder / ".gitattributes"
        if not attributes.is_file() or "export-ignore" not in attributes.read_text():
            print(f"note: {tag} did not mark private files yet, so the folder has them too")
        return

    if run("git", "status", "--porcelain"):
        print("note: your uncommitted changes are not in it")
    for other in sorted(EXPORTS.iterdir()):
        if other != folder:
            print(f"compare: git diff --no-index .export/{other.name} .export/{name}")
    # A release stops for the same reasons. The folder stays, to look at them.
    check_export(folder)


def main(args: list[str]) -> int:
    """Runs the command line; returns the exit code."""
    parser = argparse.ArgumentParser(description="Write the source that becomes public into a folder, to read it.")
    parser.add_argument("tag", nargs="?", default="", help="a release, such as v0.2.0; without it, the last commit")
    options = parser.parse_args(args)
    if options.tag and not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?", options.tag):
        parser.error("name the tag of a release, such as v0.2.0")

    try:
        write(options.tag)
    except StopError as error:
        print(f"export: {error}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("export: interrupted", file=sys.stderr)
        return 130
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
