"""Requests to a server. A failure is always an error, and a token stays with its host."""

import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

from .common import StopError


class TokenStays(urllib.request.HTTPRedirectHandler):
    """Follows a redirect to another host, such as the storage of a download, without the token."""

    def redirect_request(self, request, fp, code, message, headers, address):
        following = super().redirect_request(request, fp, code, message, headers, address)
        if following and urllib.parse.urlsplit(address).netloc != urllib.parse.urlsplit(request.full_url).netloc:
            for name in ("Private-token", "Authorization"):
                following.headers.pop(name, None)
        return following


OPENER = urllib.request.build_opener(TokenStays)


class HTTPStopError(StopError):
    """A server's refusal, with its status."""

    def __init__(self, message: str, status: int):
        super().__init__(message)
        self.status = status


def call(request: urllib.request.Request) -> bytes:
    """Makes one request and returns the answer. Everything but a success is an error."""
    where = f"{request.get_method()} {request.full_url}"
    try:
        with OPENER.open(request, timeout=600) as answer:
            return answer.read()
    except urllib.error.HTTPError as error:
        reason = error.read(500).decode(errors="replace").strip()
        raise HTTPStopError(f"{where}: HTTP {error.code}: {reason}", error.code) from None
    except OSError as error:
        raise StopError(f"{where}: {error}") from None


def call_with_file(address: str, method: str, headers: dict[str, str], path: Path) -> bytes:
    """Sends a file, which is read while it is sent, and returns the answer."""
    with path.open("rb") as file:
        request = urllib.request.Request(address, file, headers, method=method)
        request.add_header("Content-Type", "application/octet-stream")
        request.add_header("Content-Length", str(path.stat().st_size))
        return call(request)
