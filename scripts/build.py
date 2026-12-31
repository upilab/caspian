#!/usr/bin/env python3
"""Makes a local build of Caspian, to try a change before it is released.

It builds the commit that is checked out, without uncommitted changes, and
publishes nothing. The build is complete: its program installs it, over
another version too, and downloads nothing. It has no signature.

It needs GITLAB_TOKEN (read_api scope) to download the components that
components.toml pins, once for each version.
"""

import argparse
import sys

from caspian_release.building import build_local
from caspian_release.common import StopError
from caspian_release.components import NAMES


def main(args: list[str]) -> int:
    """Runs the command line; returns the exit code."""
    parser = argparse.ArgumentParser(description="Make a local build of Caspian. It publishes nothing.")
    parser.add_argument(
        "--version",
        metavar="X.Y.Z",
        default="",
        help="the version that this will be, instead of the one that CHANGELOG.md asks for; the build adds -local.<n>",
    )
    parser.add_argument(
        "--rebuild",
        metavar="COMPONENT",
        choices=NAMES,
        action="append",
        default=[],
        help=f"also build this component anew ({', '.join(NAMES)}); repeat it for another one",
    )
    options = parser.parse_args(args)

    try:
        build_local(options.version, options.rebuild)
    except StopError as error:
        print(f"build: {error}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("build: interrupted", file=sys.stderr)
        return 130
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
