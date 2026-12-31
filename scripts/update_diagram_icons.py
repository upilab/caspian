#!/usr/bin/env python3
"""Puts the current icons of doc/images/icons into the diagrams, after an icon changed.

A diagram is a PNG that holds its own draw.io file, with a copy of each icon. The script finds the
copies by their title, replaces them with the current icons in the same color, and lets draw.io
export the PNG again. It changes nothing else: draw.io stays the place to change a diagram.

It needs draw.io desktop, the font JetBrains Mono and, on a machine without a screen, xvfb-run.

Usage:
  scripts/update_diagram_icons.py
"""

import base64
import os
import re
import shutil
import subprocess
import sys
import tempfile
import urllib.parse
import zlib
from pathlib import Path

DOC = Path(__file__).resolve().parent.parent / "doc"
ICONS = DOC / "images" / "icons"

# FILE_COLOR is the color of the icon files, which a diagram replaces with its own.
FILE_COLOR = "#7089a8"

# COPY is a copy of an icon in a draw.io file, and COLOR and TITLE are in the icon itself.
COPY = re.compile(r"(?<=image=data:image/svg\+xml,)[A-Za-z0-9+/=]+")
COLOR = re.compile(r'(?:stroke|fill)="(#[0-9a-fA-F]{6})"')
TITLE = re.compile(r"<title>(.*?)</title>")


def main(args: list[str]) -> int:
    """Updates every diagram that has an old icon; returns the exit code."""
    if args:
        print(__doc__.split("Usage:")[1].strip(), file=sys.stderr)
        return 2
    icons = {title(svg): svg for svg in (path.read_text(encoding="utf-8") for path in sorted(ICONS.glob("*.svg")))}
    for picture in sorted(DOC.glob("**/*.drawio.png")):
        diagram = read_diagram(picture.read_bytes())
        updated = replace_icons(diagram, icons)
        if updated != diagram:
            export(updated, picture)
        print(f"{'updated  ' if updated != diagram else 'unchanged'}  {picture.relative_to(DOC.parent)}")
    return 0


def title(svg: str) -> str:
    """Returns the title of an icon, which names it in the diagrams."""
    match = TITLE.search(svg)
    if not match:
        raise SystemExit(f"this icon has no <title>:\n{svg}")
    return match[1]


def read_diagram(png: bytes) -> str:
    """Returns the draw.io file that a PNG holds, in a compressed text chunk."""
    position = 8  # after the signature of a PNG
    while position + 12 <= len(png):
        size = int.from_bytes(png[position : position + 4])
        kind, data = png[position + 4 : position + 8], png[position + 8 : position + 8 + size]
        position += 12 + size
        if kind == b"zTXt":
            text = zlib.decompress(data.split(b"\0\0", 1)[1]).decode()
            diagram = urllib.parse.unquote(text)
            if "<mxGraphModel" in diagram:
                return diagram
    raise SystemExit("a PNG holds no diagram: export it from draw.io with a copy of the diagram, uncompressed")


def replace_icons(diagram: str, icons: dict[str, str]) -> str:
    """Returns the diagram with the current icons, each in the color that its copy has."""

    def current(copy: re.Match[str]) -> str:
        old = base64.b64decode(copy[0]).decode()
        if title(old) not in icons:
            raise SystemExit(f"a diagram has the icon {title(old)!r}, which is not in {ICONS}")
        color = COLOR.search(old)
        new = icons[title(old)].replace(FILE_COLOR, color[1] if color else FILE_COLOR)
        return base64.b64encode(new.encode()).decode()

    return COPY.sub(current, diagram)


def export(diagram: str, picture: Path) -> None:
    """Lets draw.io write the diagram as a PNG that holds it, in place of picture."""
    with tempfile.TemporaryDirectory() as folder:
        source, result = Path(folder, "diagram.drawio"), Path(folder, "diagram.png")
        source.write_text(diagram, encoding="utf-8")
        # Its own settings folder, so that an open draw.io does not take over the command. Without a
        # sandbox, which Chromium cannot make on every machine: it only opens our own diagram.
        command = ["drawio", "--no-sandbox", "--disable-gpu", f"--user-data-dir={folder}/settings"]
        command += ["--export", "--format", "png", "--embed-diagram", "--scale", "2", "--border", "0"]
        command += ["--output", str(result), str(source)]
        if not os.environ.get("DISPLAY"):
            command = ["xvfb-run", "--auto-servernum", *command]
        done = subprocess.run(command, capture_output=True, text=True, check=False)
        if not result.exists():
            raise SystemExit(f"draw.io did not export {picture.name}:\n{done.stdout}{done.stderr}")
        shutil.copyfile(result, picture)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
