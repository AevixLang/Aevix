#!/usr/bin/env python3
"""Exercise the two multi-module projects with the real v0.9 native CLI."""

from __future__ import annotations

import argparse
from pathlib import Path
import shutil
import subprocess
import tempfile


def command(binary: Path, cwd: Path, *args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [str(binary), *args],
        cwd=cwd,
        check=False,
        text=True,
        encoding="utf-8",
        capture_output=True,
        timeout=120,
    )


def success(result: subprocess.CompletedProcess[str]) -> None:
    assert result.returncode == 0, (result.args, result.stdout, result.stderr)


def expect(
    result: subprocess.CompletedProcess[str],
    *,
    status: int = 0,
    stdout: str = "",
    stderr_contains: str = "",
) -> None:
    assert result.returncode == status, (result.args, result.returncode, result.stdout, result.stderr)
    assert result.stdout == stdout, (result.args, result.stdout, result.stderr)
    if stderr_contains:
        assert stderr_contains in result.stderr, (result.args, result.stderr)
    else:
        assert not result.stderr, (result.args, result.stderr)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--aevix", type=Path, required=True)
    parser.add_argument("--aevix-pm", type=Path, required=True)
    args = parser.parse_args()
    aevix = args.aevix.resolve(strict=True)
    pm = args.aevix_pm.resolve(strict=True)
    sources = Path(__file__).resolve().parents[1]
    with tempfile.TemporaryDirectory(prefix="aevix-project-acceptance-") as tmp:
        base = Path(tmp)
        ledger = Path(shutil.copytree(sources / "ledger-stream", base / "ledger"))
        config = Path(shutil.copytree(sources / "json-config-check", base / "config"))

        manifest = ledger / "aevix.toml"
        pinned_lock = (ledger / "aevix.lock").read_bytes()
        manifest_before = manifest.read_bytes()
        success(command(pm, ledger, "install"))
        assert (ledger / "aevix.lock").read_bytes() == pinned_lock
        assert manifest.read_bytes() == manifest_before
        success(command(aevix, ledger, "test"))
        success(command(aevix, config, "test"))
        success(command(aevix, ledger, "build"))
        success(command(aevix, config, "build"))

        def rows(data: bytes, **expected: object) -> None:
            (ledger / "inputs.tsv").write_bytes(data)
            expect(command(aevix, ledger, "run", "--", "inputs.tsv"), **expected)

        rows(b"food\t120\r\n\r\nbooks\t50\nfood\t-20", stdout="food\t100\nbooks\t50\n")
        rows(b"", stdout="")
        rows(b"bus\t1\n" * 20000, stdout="bus\t20000\n")
        rows(b"food\t1\nbad\n", status=2, stderr_contains="line 2:")
        rows(b"food\t2147483647\nfood\t1\n", status=2, stderr_contains="total exceeds")
        rows(b"x" * 4097, status=2, stderr_contains="exceeds 4096 bytes")
        expect(command(aevix, ledger, "run", "--", "missing.tsv"), status=2, stderr_contains="cannot open")

        def doc(data: bytes, **expected: object) -> None:
            (config / "document.json").write_bytes(data)
            expect(command(aevix, config, "run", "--", "document.json"), **expected)

        doc(b'{\r\n  "active": true,\r\n "values": [1, null, "two"]\r\n}', stdout="valid\n")
        doc(b"[1, 2]", status=1, stderr_contains="root must be an object")
        doc(b'{"active": }', status=1, stderr_contains="byte ")
        doc(b" " * 65537, status=2, stderr_contains="a line exceeds")
        doc(b"\n" * 4097, status=2, stderr_contains="4096 lines")
        expect(command(aevix, config, "run", "--", "missing.json"), status=2, stderr_contains="cannot open")

    print("Aevix project acceptance passed")


if __name__ == "__main__":
    main()
