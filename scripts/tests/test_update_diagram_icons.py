"""Tests of update_diagram_icons.py. They need no draw.io."""

import base64
import unittest
import urllib.parse
import zlib

import update_diagram_icons as script

OLD = '<svg stroke="{}"><title>A key</title><path d="M1 1"/></svg>'
NEW = '<svg stroke="{}"><title>A key</title><path d="M2 2"/></svg>'


def diagram(svg: str) -> str:
    """Returns a draw.io file with one icon."""
    copy = base64.b64encode(svg.encode()).decode()
    return f'<mxGraphModel><mxCell style="shape=image;image=data:image/svg+xml,{copy};"/></mxGraphModel>'


def chunk(kind: bytes, data: bytes) -> bytes:
    """Returns a part of a PNG, with a checksum that nobody reads."""
    return len(data).to_bytes(4) + kind + data + bytes(4)


class UpdateDiagramIcons(unittest.TestCase):
    def test_a_new_icon_keeps_the_color_of_its_copy(self) -> None:
        icons = {"A key": NEW.format(script.FILE_COLOR)}
        got = script.replace_icons(diagram(OLD.format("#fde047")), icons)
        self.assertEqual(got, diagram(NEW.format("#fde047")))

    def test_a_current_icon_changes_nothing(self) -> None:
        now = diagram(NEW.format("#ffffff"))
        self.assertEqual(script.replace_icons(now, {"A key": NEW.format(script.FILE_COLOR)}), now)

    def test_an_unknown_icon_is_an_error(self) -> None:
        with self.assertRaisesRegex(SystemExit, "A key"):
            script.replace_icons(diagram(OLD.format("#ffffff")), {})

    def test_the_diagram_is_read_from_the_png(self) -> None:
        text = zlib.compress(urllib.parse.quote(diagram(OLD)).encode())
        png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", b"size") + chunk(b"zTXt", b"mxfile\0\0" + text)
        self.assertEqual(script.read_diagram(png), diagram(OLD))
        with self.assertRaisesRegex(SystemExit, "no diagram"):
            script.read_diagram(png[:20])


if __name__ == "__main__":
    unittest.main()
