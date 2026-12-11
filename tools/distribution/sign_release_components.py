#!/usr/bin/env python3
"""Verify the exact extracted CI assets and sign each platform's split manifest."""

import argparse
import json
from pathlib import Path
import re
import subprocess
import tempfile

from build_bundle import digest

DOMAIN = b"aevix-components-v1\n"
TARGETS = ("darwin-arm64", "linux-amd64")
HEX64 = re.compile(r"[0-9a-f]{64}")
VERSION = re.compile(r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)")


def exact_split_payload(directory, full, version, target):
    metadata = directory / f"aevix-components-{target}.json"
    if metadata.stat().st_size > 16 << 10:
        raise ValueError("split manifest is too large")
    raw = metadata.read_bytes()
    item = json.loads(raw)
    if (item.get("schema") != 1 or item.get("version") != version or item.get("target") != target
            or item.get("full_sha256") != digest(full)):
        raise ValueError("unsigned split manifest does not describe the exact supplied full release")
    for kind in ("core", "llvm"):
        part = item[kind]
        sha = part["sha256"]
        if not isinstance(sha, str) or not HEX64.fullmatch(sha):
            raise ValueError(f"{kind}: invalid archive SHA-256")
        expected = (f"aevix-{version}-{target}-core.tar.gz" if kind == "core"
                    else f"aevix-llvm-{target}-{sha}.tar.gz")
        if part["asset"] != expected:
            raise ValueError(f"{kind}: unexpected archive asset name")
        archive = directory / expected
        if not archive.is_file() or archive.stat().st_size != part["bytes"] or digest(archive) != sha:
            raise ValueError(f"{kind}: exact supplied archive does not match the split manifest")
        if kind == "llvm" and not HEX64.fullmatch(part.get("tree_sha256", "")):
            raise ValueError("LLVM component is missing its verified tree digest")
    return raw


def openssl(*command):
    run = subprocess.run(["openssl", *map(str, command)], capture_output=True)
    if run.returncode != 0:
        raise ValueError(run.stderr.decode(errors="replace").strip())
    return run.stdout


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", required=True)
    parser.add_argument("--target", required=True, choices=TARGETS)
    parser.add_argument("--assets", required=True, type=Path)
    parser.add_argument("--full-archive", required=True, type=Path)
    parser.add_argument("--private-key", required=True, type=Path)
    parser.add_argument("--public-key", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    a = parser.parse_args()
    if not VERSION.fullmatch(a.version):
        parser.error("production component signing needs an exact stable release version")
    if a.output.exists():
        parser.error(f"will not replace {a.output}")
    try:
        payload = exact_split_payload(a.assets, a.full_archive, a.version, a.target)
        with tempfile.TemporaryDirectory(prefix="aevix-component-sign-") as tmp:
            message = Path(tmp) / "message"
            signature_path = Path(tmp) / "signature"
            message.write_bytes(DOMAIN + payload)
            signature = openssl("pkeyutl", "-sign", "-inkey", a.private_key, "-rawin", "-in", message)
            if len(signature) != 64:
                raise ValueError("release signer did not produce an Ed25519 signature")
            signature_path.write_bytes(signature)
            openssl("pkeyutl", "-verify", "-pubin", "-inkey", a.public_key, "-rawin", "-in", message,
                    "-sigfile", signature_path)
        with a.output.open("xb") as f:
            f.write(signature)
    except (ValueError, KeyError, OSError) as exc:
        parser.error(str(exc))


if __name__ == "__main__":
    main()
