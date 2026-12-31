"""The checksums of a release's files, and their signature with the release key.

`caspian self-update` accepts only a release with this signature. openssl does
the work, and asks for the passphrase of the key.
"""

import base64
import os
import subprocess
from pathlib import Path

from .common import REPO, StopError, sha256, step, succeeds

# PUBLIC_KEY is what Caspian has built in: the 32 bytes of the key, in base64.
PUBLIC_KEY = REPO / "internal" / "selfupdate" / "release-key.pub"
# ED25519 is what openssl wants before these bytes: the DER header of a public Ed25519 key.
ED25519 = bytes.fromhex("302a300506032b6570032100")
SUMS = "SHA256SUMS"
SIGNATURE = f"{SUMS}.sig"


def write_sums(folder: Path) -> None:
    """Writes the checksums of every file at the top of a folder."""
    paths = sorted(path for path in folder.iterdir() if path.is_file() and not path.name.startswith(SUMS))
    (folder / SUMS).write_text("".join(f"{sha256(path)}  {path.name}\n" for path in paths))


def check_sums(folder: Path) -> None:
    """Stops when a file changed since its checksum was written."""
    for line in (folder / SUMS).read_text().splitlines():
        checksum, name = line.split("  ", 1)
        if sha256(folder / name) != checksum:
            raise StopError(f"{name} does not match its checksum")


def release_key() -> Path:
    """Returns the file of the private key, and stops when there is none."""
    path = Path(os.environ.get("CASPIAN_RELEASE_KEY") or Path.home() / "caspian-release.pem")
    if not path.is_file():
        raise StopError(f"there is no release key in {path}, and CASPIAN_RELEASE_KEY names no other file")
    return path


def sign(folder: Path) -> None:
    """Signs the checksums of a release."""
    key, raw = release_key(), folder.parent / "signature"
    step(f"Signing with {key}")
    # Not captured, so that openssl can ask for the passphrase.
    command = ["openssl", "pkeyutl", "-sign", "-rawin", "-inkey", key, "-in", folder / SUMS, "-out", raw]
    if subprocess.run([str(part) for part in command]).returncode != 0:
        raise StopError("openssl could not sign")
    (folder / SIGNATURE).write_bytes(base64.b64encode(raw.read_bytes()))


def verify(folder: Path) -> None:
    """Stops unless the key of the public key that Caspian has built in signed the checksums."""
    if not (folder / SIGNATURE).is_file():
        raise StopError(f"{folder} has no signature")
    raw = folder.parent / "signature"
    raw.write_bytes(base64.b64decode((folder / SIGNATURE).read_bytes()))
    key = folder.parent / "public_key"
    key.write_bytes(ED25519 + base64.b64decode(PUBLIC_KEY.read_text()))
    public = ("-pubin", "-keyform", "DER", "-inkey", key, "-rawin", "-in", folder / SUMS, "-sigfile", raw)
    if not succeeds("openssl", "pkeyutl", "-verify", *public):
        raise StopError(f"the signature is not from the key of {PUBLIC_KEY.name}; nothing was published")
