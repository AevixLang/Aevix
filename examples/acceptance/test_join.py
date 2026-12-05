#!/usr/bin/env python3
"""Build Join outside the checkout and compare native output to a Python oracle."""
from __future__ import annotations

import argparse
from pathlib import Path
import shutil
import subprocess
import tempfile


def run(binary: Path, cwd: Path, *args: str, stdin: bytes | None = None):
    return subprocess.run(
        [str(binary), *args], cwd=cwd, input=stdin, capture_output=True, timeout=120
    )


def check(result, code=0, diagnostic=b"", *, build=False):
    assert result.returncode == code, (result.args, result.returncode, result.stdout, result.stderr)
    assert diagnostic in result.stderr, (result.args, result.stderr)
    if code == 0 and not build:
        assert not result.stderr, (result.args, result.stderr)


def compare_files(actual, expected):
    with actual.open("rb") as a, expected.open("rb") as b:
        offset = 0
        while chunk := b.read(65536):
            assert a.read(len(chunk)) == chunk, f"incorrect output at or after byte {offset}"
            offset += len(chunk)
        assert not a.read(1), "output contains extra bytes"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--aevix", type=Path, required=True)
    parser.add_argument("--aevix-pm", type=Path, required=True)
    parser.add_argument("--stress", action="store_true")
    args = parser.parse_args()
    aevix = args.aevix.resolve(strict=True)
    pm = args.aevix_pm.resolve(strict=True)
    examples = Path(__file__).resolve().parents[1]
    with tempfile.TemporaryDirectory(prefix="Aevix Join проверка ") as work:
        root = Path(work)
        project = shutil.copytree(
            examples / "aevix-join", root / "join",
            ignore=shutil.ignore_patterns("lib", ".aevix"),
        )
        shutil.copytree(examples / "table-format", root / "table-format")
        manifest = project / "aevix.toml"
        lock = project / "aevix.lock"
        before = (manifest.read_bytes(), lock.read_bytes())
        check(run(pm, project, "install", "--locked", "--offline"))
        check(run(aevix, root / "table-format", "test"), build=True)
        check(run(aevix, project, "test"), build=True)
        check(run(aevix, project, "build", "-o", "join"), build=True)
        assert (manifest.read_bytes(), lock.read_bytes()) == before

        join = project / "join"
        table = project / "lookup.tsv"
        table.write_bytes("b\tBob\r\nКлюч\tИмя\r\nempty\t".encode())
        inp = project / "input.tsv"
        out = project / "out.tsv"
        sample = "Ключ\tone\r\nb\t\r\nempty\tlast".encode()
        expected = "Ключ\tone\tИмя\nb\t\tBob\nempty\tlast\t\n".encode()
        inp.write_bytes(sample)
        check(run(join, project, table.name, inp.name, out.name))
        assert out.read_bytes() == expected
        check(run(join, project, table.name, "-", out.name, stdin=sample))
        assert out.read_bytes() == expected

        check(run(join, project, table.name, "-", out.name,
                  stdin=b"b\tfirst\nunknown\tlast"), 2, b"-:2: unknown key")
        assert out.read_bytes() == expected
        check(run(join, project, table.name, "-", out.name,
                  stdin=b"b\tfirst\nb\tbad\tthird"), 2, b"-:2: too many columns at column 3, byte 5")
        assert out.read_bytes() == expected
        check(run(join, project, table.name, "-", out.name,
                  stdin=b"b\tfirst\n" + b"x" * 4097), 2, b"-:2: line exceeds 4096 bytes")
        assert out.read_bytes() == expected
        check(run(join, project, table.name, "-", out.name,
                  stdin=b"\tempty\n"), 2, b"-:1: empty key")
        assert out.read_bytes() == expected
        check(run(join, project, table.name, "-", out.name, stdin=b"b\tnul\0"),
              2, b"-:1: NUL or embedded line terminator")
        assert out.read_bytes() == expected
        check(run(join, project, "--skip-missing", table.name, "-", out.name,
                  stdin=b"unknown\tfirst\nb\tlast"))
        assert out.read_bytes() == b"b\tlast\tBob\n"
        check(run(join, project, table.name, "-", out.name, stdin=b""))
        assert out.read_bytes() == b""
        check(run(join, project, "--bogus"), 2, b"invalid option")
        assert b"Usage: aevix-join" in run(join, project, "--help").stdout

        table.write_bytes(b"b\tBob\nb\tduplicate")
        check(run(join, project, table.name, inp.name, out.name), 2, b"lookup.tsv:2: duplicate")
        assert out.read_bytes() == b""
        table.write_bytes(b"b\tBob")
        (project / "destination").mkdir()
        check(run(join, project, table.name, "-", "destination", stdin=b"b\tx"),
              2, b"cannot commit output")
        assert (project / "destination").is_dir()
        assert not list(project.glob(".aevix-output.*"))
        assert not list(project.glob(".aevix-stage.*"))

        count = 1_000_000 if args.stress else 20_000
        table.write_bytes(b"".join(f"{i}\tname-{i}\n".encode() for i in range(503)))
        with inp.open("wb") as stream:
            for i in range(count):
                stream.write(f"{(i * 43) % 503}\titem-{i}\n".encode())
        reference = project / "reference.tsv"
        names = dict(row.split(b"\t") for row in table.read_bytes().splitlines())
        with inp.open("rb") as source, reference.open("wb") as target:
            for raw in source:
                record = raw.rstrip(b"\n")
                key, _ = record.split(b"\t")
                target.write(record + b"\t" + names[key] + b"\n")
        check(run(join, project, table.name, inp.name, out.name))
        compare_files(out, reference)
        if args.stress:
            with inp.open("ab") as stream:
                stream.write(b"0\tone-too-many\n")
            check(run(join, project, table.name, inp.name, out.name),
                  2, b"input.tsv:1000001: input row limit exceeded")
            compare_files(out, reference)
    print(f"Aevix Join acceptance passed ({count:,} input rows, byte-for-byte oracle)")


if __name__ == "__main__":
    main()
