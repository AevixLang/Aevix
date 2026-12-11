#!/usr/bin/env python3
"""Sign the official package catalog with an independently held Ed25519 key."""

import argparse
import base64
from datetime import datetime, timedelta, timezone
import json
from pathlib import Path
import re
import subprocess
import tempfile

from build_bundle import digest, source_commit

ROOT = Path(__file__).resolve().parents[2]
DOMAIN = b"aevix-package-catalog-v1\n"
OFFICIAL_NAME = "aevixlang/aevixlanguage"
VERSION = re.compile(r"(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})")


def openssl_call(args):
    run = subprocess.run(["openssl", *args], stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    if run.returncode:
        raise ValueError(f"OpenSSL failed: {run.stderr.decode(errors='replace').strip()}")
    return run.stdout


def verify(key, payload, signature, directory):
    message = directory / "verify-message"
    signed = directory / "verify-signature"
    message.write_bytes(DOMAIN + payload)
    signed.write_bytes(signature)
    openssl_call(["pkeyutl", "-verify", "-pubin", "-inkey", str(key),
                  "-rawin", "-in", str(message), "-sigfile", str(signed)])


def previous_rows(input_file, pub, directory):
    if input_file is None:
        return []
    size = input_file.stat().st_size
    if size > (2 << 20) * 4 // 3 + 1024:
        raise ValueError("the prior catalog envelope exceeds the limit")
    envelope = json.loads(input_file.read_text())
    payload = base64.b64decode(envelope["payload"], validate=True)
    signature = bytes.fromhex(envelope["signature"])
    if len(signature) != 64 or len(payload) > 2 << 20:
        raise ValueError("invalid prior catalog envelope")
    verify(pub, payload, signature, directory)
    value = json.loads(payload)
    rows = value.get("releases")
    if value.get("schema") != 1 or not isinstance(rows, list) or len(rows) > 8192:
        raise ValueError("unsupported prior catalog schema")
    return rows


def merge_catalog(rows, new_entry, now, lifetime):
    result = {}
    for entry in rows:
        identity = (entry["name"], entry["version"])
        if identity in result:
            raise ValueError(f"duplicate prior catalog identity: {identity}")
        result[identity] = entry
    identity = (new_entry["name"], new_entry["version"])
    if identity in result and result[identity] != new_entry:
        raise ValueError("will not replace an already cataloged version with different content")
    result[identity] = new_entry
    if len(result) > 8192:
        raise ValueError("catalog has too many releases")
    def utc(t):
        return t.astimezone(timezone.utc).isoformat(timespec="seconds").replace("+00:00", "Z")
    return {"schema": 1, "issued_at": utc(now), "expires_at": utc(now + lifetime),
            "releases": [result[key] for key in sorted(result)]}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", required=True, help="exact stable package and Aevix release version")
    parser.add_argument("--source-commit", required=True, help="the reviewed exact release source SHA")
    parser.add_argument("--minimum-compiler", default="0.16.0")
    parser.add_argument("--asset", required=True, type=Path, help="aevix-package.tar.gz")
    parser.add_argument("--private-key", required=True, type=Path)
    parser.add_argument("--public-key", required=True, type=Path)
    parser.add_argument("--previous", type=Path)
    parser.add_argument("--days", type=int, default=30)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    if not VERSION.fullmatch(args.version) or not VERSION.fullmatch(args.minimum_compiler):
        parser.error("use exact stable versions")
    if not 1 <= args.days <= 30 or args.asset.name != "aevix-package.tar.gz":
        parser.error("expected aevix-package.tar.gz and a catalog valid from 1 to 30 days")
    if args.output.exists():
        parser.error(f"will not overwrite {args.output}")
    try:
        catalog_key = openssl_call(["pkey", "-pubin", "-in", str(args.public_key), "-outform", "DER"])
        release_key = openssl_call(["pkey", "-pubin", "-in", str(ROOT / "docs/keys/aevix-release-ed25519.pub.pem"),
                                    "-outform", "DER"])
        if catalog_key == release_key:
            raise ValueError("use a separate Ed25519 key for the package catalog, not the release key")
        commit = source_commit(ROOT, args.source_commit)
        asset_sha = digest(args.asset)
        new_entry = {"name": OFFICIAL_NAME, "version": args.version, "commit": commit,
                     "archive_sha256": asset_sha, "publisher": "official",
                     "min_compiler": args.minimum_compiler}
        with tempfile.TemporaryDirectory(prefix="aevix-catalog-sign-") as work:
            scratch = Path(work)
            signed_catalog = merge_catalog(previous_rows(args.previous, args.public_key, scratch), new_entry,
                                          datetime.now(timezone.utc), timedelta(days=args.days))
            payload = json.dumps(signed_catalog, sort_keys=True, separators=(",", ":")).encode()
            if len(payload) > 2 << 20:
                raise ValueError("signed catalog payload exceeds the limit")
            raw = scratch / "message"
            raw.write_bytes(DOMAIN + payload)
            signature = openssl_call(["pkeyutl", "-sign", "-inkey", str(args.private_key),
                                      "-rawin", "-in", str(raw)])
            if len(signature) != 64:
                raise ValueError("the supplied signer did not produce an Ed25519 signature")
            verify(args.public_key, payload, signature, scratch)
        envelope = {"payload": base64.b64encode(payload).decode("ascii"),
                    "signature": signature.hex()}
        with args.output.open("x", encoding="utf-8") as file:
            json.dump(envelope, file, sort_keys=True, separators=(",", ":"))
            file.write("\n")
    except (ValueError, KeyError, OSError) as exc:
        parser.error(str(exc))


if __name__ == "__main__":
    main()
