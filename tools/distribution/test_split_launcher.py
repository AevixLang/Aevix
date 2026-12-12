"""A split bootstrap checks what it downloads and skips cached LLVM."""

import hashlib
import os
from pathlib import Path
import subprocess
from tempfile import TemporaryDirectory
from unittest import TestCase

from render_release import render_launcher


class SplitLauncherTest(TestCase):
    def test_selects_only_the_verified_missing_components(self):
        def sha(data):
            return hashlib.sha256(data).hexdigest()

        v, target = "0.16.0", "darwin-arm64"
        core, llvm = b"core fixture", b"LLVM fixture"
        core_name = f"aevix-{v}-{target}-core.tar.gz"
        llvm_name = f"aevix-llvm-{target}-{sha(llvm)}.tar.gz"
        code = f'''#!/bin/sh
set -eu
case "$1" in
component-plan)
    [ "$2" = "--plan-lines" ]
    printf 'core %s %s\n' '{core_name}' '{sha(core)}'
    printf 'llvm %s %s %s\n' '{llvm_name}' '{sha(llvm)}' "$FIXTURE_NEED_LLVM"
    ;;
install-components)
    printf 'installed via signed components\n' ;;
*) exit 7 ;;
esac
'''.encode()
        with TemporaryDirectory() as work:
            root = Path(work)
            bin_path, assets = root / "fakes", root / "assets"
            bin_path.mkdir()
            assets.mkdir()
            (assets / f"aevix-install-{target}").write_bytes(code)
            (assets / f"aevix-components-{target}.json").write_bytes(b"signed manifest fixture")
            (assets / f"components-{target}.ed25519").write_bytes(b"x" * 64)
            (assets / core_name).write_bytes(core)
            (assets / llvm_name).write_bytes(llvm)
            fakes = {
                "id": "#!/bin/sh\necho 501\n",
                "uname": "#!/bin/sh\ncase \"$1\" in -s) echo Darwin;; -m) echo arm64;; esac\n",
                "curl": '''#!/bin/sh
set -eu
out=""
url=""
while [ "$#" -gt 0 ]; do
    case "$1" in
        --output) out=$2; shift ;;
        https://github.com/AevixLang/AevixLanguage/releases/download/v0.16.0/*) url=$1 ;;
    esac
    shift
done
[ -n "$out" ] && [ -n "$url" ]
name=${url##*/}
printf '%s\n' "$name" >> "$FIXTURE_LOG"
cp "$FIXTURE_ASSETS/$name" "$out"
''',
            }
            for name, body in fakes.items():
                p = bin_path / name
                p.write_text(body)
                p.chmod(0o755)
            script = root / "install.sh"
            rows = {target: ("1" * 64, sha(code), "2" * 128)}
            script.write_text(render_launcher(v, "3" * 64, rows, components=True))
            log = root / "curl.log"
            for need, expected in (("false", False), ("true", True)):
                log.write_text("")
                env = {**os.environ, "PATH": f"{bin_path}:{os.environ['PATH']}",
                       "FIXTURE_ASSETS": str(assets), "FIXTURE_LOG": str(log),
                       "FIXTURE_NEED_LLVM": need}
                p = subprocess.run(["sh", script, "--user"], env=env, capture_output=True, text=True)
                self.assertEqual(p.returncode, 0, p.stderr)
                self.assertIn("installed via signed components", p.stdout)
                self.assertEqual(llvm_name in log.read_text().splitlines(), expected)
            (assets / core_name).write_bytes(b"bad")
            p = subprocess.run(["sh", script, "--user"], env=env, capture_output=True, text=True)
            self.assertNotEqual(p.returncode, 0)
            self.assertIn("failed SHA-256 verification", p.stderr)
            self.assertNotIn("installed via signed components", p.stdout)
