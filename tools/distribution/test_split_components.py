"""A byte-identical LLVM component is reusable across language releases."""

import hashlib
import json
from pathlib import Path
import tarfile
from tempfile import TemporaryDirectory
from unittest import TestCase

from build_bundle import emit_split_packages


class SplitDistributionTest(TestCase):
    def test_components_reassemble_the_full_layout(self):
        with TemporaryDirectory() as work:
            root = Path(work)
            stage = root / "install"
            contents = {
                "bin/aevix": b"language",
                "libexec/aevix/aevix-frontend": b"frontend",
                "libexec/aevix/stdlib/io.aev": b"source",
                "libexec/aevix/lib/libLLVM.dylib": b"loader library",
                "libexec/aevix/llvm/bin/opt": b"LLVM native tool",
                "share/aevix/install.json": b"version",
            }
            for name, value in contents.items():
                target = stage / name
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_bytes(value)
                if "/bin/" in name:
                    target.chmod(0o755)
            first_path, second_path = root / "x", root / "y"
            first = emit_split_packages(stage, first_path, "0.16.0", "darwin-arm64", "ab" * 32)
            (stage / "bin/aevix").write_bytes(b"new language")
            second = emit_split_packages(stage, second_path, "0.17.0", "darwin-arm64", "ab" * 32)
            self.assertEqual(first["llvm"], second["llvm"])
            self.assertNotEqual(first["core"]["sha256"], second["core"]["sha256"])
            self.assertEqual(first, json.loads((first_path / "aevix-components-darwin-arm64.json").read_text()))
            complete = {}
            for part in ("llvm", "core"):
                e = first[part]
                bundle = first_path / e["asset"]
                self.assertEqual(e["bytes"], bundle.stat().st_size)
                self.assertEqual(e["sha256"], hashlib.sha256(bundle.read_bytes()).hexdigest())
                with tarfile.open(bundle) as archive:
                    for member in archive:
                        if member.isfile():
                            self.assertNotIn(member.name, complete)
                            with archive.extractfile(member) as f:
                                complete[member.name] = f.read()
            self.assertEqual(contents, complete)
            self.assertEqual((first_path / first["llvm"]["asset"]).read_bytes(),
                             (second_path / second["llvm"]["asset"]).read_bytes())
            with self.assertRaises(FileExistsError):
                emit_split_packages(stage, first_path, "0.17.0", "darwin-arm64", "ab" * 32)
