#!/usr/bin/env python3
"""Makes a release of Caspian: builds, signs, tags and publishes it.

A maintainer runs it, with the release key, in an instance of their own where
no agent runs:

1. It checks the tools, the key, the repository (clean, on main) and that
   GitHub can take the release, chooses the version from the section
   "Unreleased" of CHANGELOG.md or --version, and asks.
2. It gives that section its version, in a commit, and builds the files as
   build.py does, with the licenses and the sources.
3. It signs the checksums; openssl asks for the passphrase of the key.
4. It pushes the commit and the tag v<version>. A failure before this takes
   the commit back, so nothing happened.
5. It uploads the files to GitLab's packages and creates the GitLab Release.
6. It publishes the release on GitHub, as publish.py does.

When step 5 or 6 fails, --continue goes on with the files that are built and
signed. Uploading the same file twice is harmless.

--pre <label> makes a pre-release for testers, such as 0.3.0-rc.1, from a
commit on main or develop. It leaves the changelog as it is and stays in
GitLab, with one more file: the complete folder, for a tester who cannot reach
GitLab.

It needs what build.py needs, openssl, GITLAB_TOKEN (api scope), the release
key in ~/caspian-release.pem or in the file that CASPIAN_RELEASE_KEY names,
and for GitHub what publish.py needs.
"""

import argparse
import re
import shutil
import sys
from datetime import UTC, datetime
from pathlib import Path

from caspian_release import building, components, gitlab, publishing, signature
from caspian_release.changelog import CHANGELOG, prerelease, released, select_version, unreleased
from caspian_release.common import WORK, StopError, run, step, succeeds
from caspian_release.github import Repository


def check_branch(label: str, commits: bool) -> None:
    """Stops unless the commit is on a branch that releases come from.

    That is main, so a release contains reviewed, merged code, and develop too for a pre-release. Both
    are protected. The commit's code runs beside the release key and a maintainer's tokens, so no other
    branch may be released. A run that commits something needs the branch itself, at its last commit.
    """
    branches = ["main", "develop"] if label else ["main"]
    run("git", "fetch", "--quiet", "--tags", "origin")
    if commits:
        current = run("git", "rev-parse", "--abbrev-ref", "HEAD")
        if current not in branches or run("git", "rev-parse", "HEAD") != run("git", "rev-parse", f"origin/{current}"):
            raise StopError(f"check out {' or '.join(branches)} first, at the last commit of origin")
    elif not any(succeeds("git", "merge-base", "--is-ancestor", "HEAD", f"origin/{name}") for name in branches):
        raise StopError(f"this commit is not on {' or '.join(branches)}; build.py builds any commit")


def confirm(question: str) -> None:
    """Asks a question, and stops unless the answer is yes."""
    try:
        answer = input(f"{question} [y/N] ")
    except EOFError:
        answer = ""
    if answer.strip().lower() != "y":
        raise StopError("stopped")


def rebuild(names: list[str]) -> list[components.Component]:
    """Builds new versions of components, publishes them, and pushes their pins, so that the tag holds them."""
    built = []
    for name in names:
        built.append(components.rebuild(name))
        components.publish_and_pin(built[-1])
    pins = ", ".join(f"{part.name} {part.version}" for part in built)
    run("git", "commit", "--quiet", "-m", f"Pin {pins}", "components.toml")
    run("git", "push", "--quiet", "origin", "HEAD")
    print(f"pinned in components.toml, committed and pushed: {pins}")
    return built


def prepare(version: str, label: str, changes: str, parts: list[components.Component]) -> Path:
    """Builds and signs a release, and pushes its tag. Until that push, a failure leaves nothing behind."""
    before, tag = run("git", "rev-parse", "HEAD"), f"v{version}"
    try:
        if not label:
            CHANGELOG.write_text(released(CHANGELOG.read_text(), version, f"{datetime.now(UTC):%F}"))
            run("git", "commit", "--quiet", "-m", f"Release {version}", "CHANGELOG.md")

        folder = building.build(version, parts)
        if label:
            building.add_archive(folder, version, parts)
        building.add_sources(folder, version, changes)
        signature.sign(folder)
        signature.verify(folder)

        step(f"Tagging {tag}")
        message = folder.parent / "message"
        message.write_text(f"Caspian {version}\n\n{changes}\n")
        # verbatim keeps the "### " headings, which Git would otherwise strip as comments.
        run("git", "tag", "--annotate", "--cleanup=verbatim", "--file", message, tag)

        # The release's commit changes only the changelog, so it needs no pipeline.
        branch = [] if label else ["HEAD:main"]
        run("git", "push", "--quiet", "--atomic", "-o", "ci.skip", "origin", *branch, tag)
    except BaseException:
        succeeds("git", "tag", "--delete", tag)
        shutil.rmtree(WORK / version, ignore_errors=True)
        # --keep leaves every other change in the checkout alone.
        run("git", "reset", "--quiet", "--keep", before)
        # It keeps the new changelog too, when the commit of it did not succeed.
        run("git", "checkout", "--quiet", before, "--", "CHANGELOG.md")
        print("release: stopped before anything was pushed; run it again when the cause is gone", file=sys.stderr)
        raise
    print(f"{tag} is pushed; if the rest fails, go on with: scripts/release.py --continue {tag}")
    return folder


def finish(version: str, folder: Path) -> None:
    """Publishes a release that is built, signed and tagged: in GitLab, and a final one on GitHub too."""
    signature.verify(folder)
    signature.check_sums(folder)

    step("Publishing in GitLab")
    for path in sorted(folder.iterdir()):
        gitlab.upload("caspian", version, path)
    gitlab.create_release(version, folder)

    if "-" not in version:
        publishing.publish(version, Repository(publishing.MAIN), Repository(publishing.COMPONENTS))
    step(f"Released Caspian {version}")


def release(options: argparse.Namespace) -> None:
    """Makes a new release."""
    label, rebuilt = options.pre, options.rebuild
    step("Checking")
    building.check_tools(rebuilt, ("openssl",))
    signature.release_key()
    gitlab.token()
    building.check_clean()
    check_branch(label, commits=not label or bool(rebuilt))

    changes, tags = unreleased(CHANGELOG.read_text()), run("git", "tag", "--list", "v*").splitlines()
    version = select_version(changes, tags, options.bump, options.version)
    if label:
        version = prerelease(version, label, tags, WORK)
    else:
        publishing.check(version, Repository(publishing.MAIN), Repository(publishing.COMPONENTS))

    parts = components.pinned(rebuilt)
    where = "GitLab" if label else "GitLab and GitHub"
    if not options.yes:
        confirm(f"Release {version} from {run('git', 'rev-parse', '--short', 'HEAD')} in {where}?")

    if rebuilt:
        step("Building components")
        parts += rebuild(rebuilt)

    finish(version, prepare(version, label, changes, parts))


def go_on(tag: str) -> None:
    """Continues a release whose files are built and signed and whose tag is pushed."""
    version = tag.removeprefix("v")
    folder = WORK / version / "release"
    if not folder.is_dir():
        raise StopError(f"{folder} is not there: go on where the release was built")
    if not succeeds("git", "ls-remote", "--exit-code", "--tags", "origin", f"refs/tags/{tag}"):
        raise StopError(f"origin has no tag {tag}")
    if "-" not in version:
        publishing.check(version, Repository(publishing.MAIN), Repository(publishing.COMPONENTS))
    finish(version, folder)


def main(args: list[str]) -> int:
    """Runs the command line; returns the exit code."""
    parser = argparse.ArgumentParser(description="Make a release of Caspian: build, sign, tag and publish it.")
    choice = parser.add_mutually_exclusive_group()
    choice.add_argument(
        "--version", metavar="X.Y.Z", default="", help="release this version, not the one that CHANGELOG.md asks for"
    )
    choice.add_argument(
        "--bump", choices=("patch", "minor", "major"), default="", help="raise the version by more than the changes ask"
    )
    choice.add_argument(
        "--continue", dest="tag", metavar="TAG", help="go on after a failed upload, with the files that are built"
    )
    parser.add_argument(
        "--pre", metavar="LABEL", default="", help="make a pre-release for testers, such as rc; it stays in GitLab"
    )
    parser.add_argument(
        "--rebuild",
        metavar="COMPONENT",
        choices=components.NAMES,
        action="append",
        default=[],
        help=f"build and publish a new version of this component first ({', '.join(components.NAMES)}); repeatable",
    )
    parser.add_argument("--yes", action="store_true", help="do not ask before the release")
    options = parser.parse_args(args)
    if options.pre and not re.fullmatch(r"[0-9A-Za-z]+", options.pre):
        parser.error("--pre: a label has only letters and digits")
    if options.tag and not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?", options.tag):
        parser.error("--continue needs the tag of a release, such as v0.2.0")
    if options.tag and (options.pre or options.rebuild):
        parser.error("--continue takes no other option")

    try:
        if options.tag:
            go_on(options.tag)
        else:
            release(options)
    except StopError as error:
        print(f"release: {error}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("release: interrupted", file=sys.stderr)
        return 130
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
