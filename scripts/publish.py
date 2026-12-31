#!/usr/bin/env python3
"""Publishes a release of GitLab on GitHub.

release.py has built, signed and published the release in GitLab, and does this
for a final release. This script changes no file of it:

1. It downloads the release's files from GitLab, and checks the signature with
   the public key that Caspian has built in, then each file's checksum.
2. It publishes each component that the release needs and GitHub does not have
   yet, in the repository of the components: its file, its licenses and its
   source (caspian_release/sources.py).
3. It adds the source as one commit on top of the public repository's main,
   with the tag v<version>. The commit's author is whoever runs this.
4. It uploads the files to a draft release, compares what GitHub received, and
   publishes the draft.

A rehearsal, --to <owner>/<repository>, does the same in two other repositories:
that one, and <owner>/<repository>-components. Only there may a pre-release go.

After a failure, run it again: it continues where it stopped, and starts a
draft again. What is published stays: GitHub can change neither the tag nor the
files of an immutable release.

It needs git, openssl, and debugfs (e2fsprogs) for a new builder disk;
GITLAB_TOKEN (read_api scope) and GITHUB_TOKEN (Contents: read and write, for
the repositories). Git must reach GitHub with the same token, and commit with a
noreply address of GitHub. In a Caspian VM, the configuration of the instance
gives all of it.
"""

import argparse
import re
import sys

from caspian_release.common import StopError
from caspian_release.github import Repository
from caspian_release.publishing import COMPONENTS, MAIN, check, publish


def main(args: list[str]) -> int:
    """Runs the command line; returns the exit code."""
    parser = argparse.ArgumentParser(description="Publish a release that is in GitLab on GitHub.")
    parser.add_argument("version", help="the tag of the release, such as v0.2.0")
    parser.add_argument(
        "--to",
        metavar="OWNER/REPOSITORY",
        help="rehearse in this repository, and with the components in OWNER/REPOSITORY-components",
    )
    parser.add_argument("--check", action="store_true", help="only check that the release can be published")
    options = parser.parse_args(args)
    if not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?", options.version):
        parser.error("name a version, such as v0.2.0")
    if options.to and not re.fullmatch(r"[A-Za-z0-9-]+/[A-Za-z0-9._-]+", options.to):
        parser.error("--to needs <owner>/<repository>")
    version = options.version.removeprefix("v")

    name = options.to or MAIN
    repositories = Repository(name), Repository(f"{name}-components")

    try:
        # GitHub ignores the case of a name.
        if "-" in version and name.lower() in (MAIN, COMPONENTS):
            raise StopError(f"{version} is a pre-release, which stays in GitLab (--to rehearses with it)")
        check(version, *repositories)
        if not options.check:
            publish(version, *repositories)
    except StopError as error:
        print(f"publish: {error}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("publish: interrupted", file=sys.stderr)
        return 130
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
