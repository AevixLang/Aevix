"""A release maintainer never signs a split archive substituted after CI."""

import hashlib
import json
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest import TestCase

from sign_release_components import exact_split_payload


class SplitSigningInputs(TestCase):
    def test_refuses_component_changes_before_signing(self):
        target, version = "darwin-arm64", "0.16.0"
        with TemporaryDirectory() as work:
            folder = Path(work)
            full = folder / "full.tar.gz"
            full.write_bytes(b"full archive")
            value = {"schema": 1, "version": version, "target": target,
                     "full_sha256": hashlib.sha256(full.read_bytes()).hexdigest()}
            for kind in ("core", "llvm"):
                payload = kind.encode()
                sha = hashlib.sha256(payload).hexdigest()
                asset = (f"aevix-{version}-{target}-core.tar.gz" if kind == "core"
                         else f"aevix-llvm-{target}-{sha}.tar.gz")
                (folder / asset).write_bytes(payload)
                value[kind] = {"asset": asset, "sha256": sha, "bytes": len(payload)}
            value["llvm"]["tree_sha256"] = "a" * 64
            meta = folder / f"aevix-components-{target}.json"
            meta.write_text(json.dumps(value))
            self.assertEqual(exact_split_payload(folder, full, version, target), meta.read_bytes())
            (folder / value["llvm"]["asset"]).write_bytes(b"new")
            with self.assertRaisesRegex(ValueError, "does not match"):
                exact_split_payload(folder, full, version, target)
            with self.assertRaisesRegex(ValueError, "exact supplied full release"):
                exact_split_payload(folder, full, "0.17.0", target)
