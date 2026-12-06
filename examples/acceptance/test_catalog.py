#!/usr/bin/env python3
"""Exercise the installed compiler and Catalog against an independent byte oracle."""

from __future__ import annotations

import argparse
from pathlib import Path
import random
import shutil
import subprocess
import tempfile


def run(program, cwd, *args):
    return subprocess.run(
        [str(program), *map(str, args)], cwd=cwd,
        capture_output=True, timeout=120,
    )


def success(result, expected=None):
    assert result.returncode == 0, (result.args, result.stdout, result.stderr)
    if expected is not None:
        assert result.stdout == expected and not result.stderr, result


def error(result, code, snippet):
    assert (result.returncode, result.stdout) == (code, b""), result
    assert snippet in result.stderr, result


def preserve(path, contents):
    assert path.read_bytes() == contents
    assert not list(path.parent.glob(".aevix-output.*"))
    assert not list(path.parent.glob(".aevix-stage.*"))


def oracle(records):
    return b"AEVIX-CATALOG-1\n" + b"".join(
        key + b"\t" + value + b"\n" for key, value in sorted(records.items())
    )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--aevix", required=True, type=Path)
    parser.add_argument("--aevix-pm", required=True, type=Path)
    parser.add_argument("--stress", action="store_true")
    options = parser.parse_args()
    aevix = options.aevix.resolve(strict=True)
    pm = options.aevix_pm.resolve(strict=True)
    examples = Path(__file__).resolve().parents[1]
    with tempfile.TemporaryDirectory(prefix="Aevix Catalog проверка ") as work:
        root = Path(work)
        project = shutil.copytree(
            examples / "aevix-catalog", root / "catalog",
            ignore=shutil.ignore_patterns("lib", ".aevix"),
        )
        shutil.copytree(examples / "table-format", root / "table-format")
        manifest = project / "aevix.toml"
        lock = project / "aevix.lock"
        before = (manifest.read_bytes(), lock.read_bytes())
        success(run(pm, project, "install", "--locked", "--offline"))
        success(run(aevix, root / "table-format", "test"))
        success(run(aevix, project, "test"))
        success(run(aevix, project, "build", "-o", "catalog"))
        assert (manifest.read_bytes(), lock.read_bytes()) == before

        catalog = project / "catalog"
        source = root / "imports каталог"
        source.mkdir()
        (source / "notes.txt").write_bytes(b"not read")
        (source / "a.tsv").write_bytes("Ключ\tИмя\r\nz\tlast".encode())
        (source / "b.tsv").write_bytes(b"empty\t\nabc\tfirst\n")
        index = root / "output.index"
        records = {
            "Ключ".encode(): "Имя".encode(),
            b"z": b"last",
            b"empty": b"",
            b"abc": b"first",
        }
        expected = oracle(records)
        success(run(catalog, root, "import", source, index), b"")
        preserve(index, expected)
        success(run(catalog, root, "find", index, "Ключ"), "Имя\n".encode())
        success(run(catalog, root, "find", index, "empty"), b"\n")
        error(run(catalog, root, "find", index, "missing"), 3, b"key not found")
        byte_count = sum(len(key) + 1 + len(value) for key, value in records.items())
        success(run(catalog, root, "stats", index), f"records=4\nrecord_bytes={byte_count}\n".encode())

        (source / "b.tsv").write_bytes(b"empty\t\nabc\tfirst\ninvalid-late")
        error(run(catalog, root, "import", source, index), 2, b"b.tsv:3: invalid TSV")
        preserve(index, expected)
        (source / "b.tsv").write_bytes(b"abc\tfirst\nabc\tfirst\n")
        error(run(catalog, root, "import", source, index), 2, b"duplicate key: abc")
        preserve(index, expected)
        (source / "b.tsv").write_bytes(b"xyz\tvalue\nbad\tnul\0")
        error(run(catalog, root, "import", source, index), 2, b"invalid TSV")
        preserve(index, expected)
        error(run(catalog, root, "import", root / "missing", index), 2, b"not found")
        preserve(index, expected)

        corrupted = root / "corrupted.index"
        corrupted.write_bytes(expected + b"abc\tunexpected")
        error(run(catalog, root, "find", corrupted, "abc"), 2, b"unsorted index record")
        corrupted.write_bytes(b"NOT AEVIX\n")
        error(run(catalog, root, "stats", corrupted), 2, b"invalid index header")

        second = root / "many"
        second.mkdir()
        count = 8192 if options.stress else 433
        labels = list(range(count))
        random.Random(2026).shuffle(labels)
        records = {f"x{i}".encode(): f"item {i}".encode() for i in labels}
        for shard in range(7):
            (second / f"{shard}.tsv").write_bytes(b"".join(
                f"x{i}\titem {i}\n".encode() for i in labels[shard::7]
            ))
        expected = oracle(records)
        success(run(catalog, work, "import", second, index), b"")
        preserve(index, expected)
        success(run(catalog, work, "find", index, f"x{count - 1}"), f"item {count - 1}\n".encode())

        if options.stress:
            (second / "overflow.tsv").write_bytes(b"overflow\tx\n")
            error(run(catalog, root, "import", second, index), 2, b"record or byte limit")
            preserve(index, expected)
            oversize = root / "too-big"
            oversize.mkdir()
            (oversize / "big.tsv").write_bytes(b"".join(
                f"large{i}\t".encode() + b"x" * 2048 + b"\n" for i in range(2100)
            ))
            error(run(catalog, root, "import", oversize, index), 2, b"record or byte limit")
            preserve(index, expected)

        too_many = root / "too-many"
        too_many.mkdir()
        for i in range(257):
            (too_many / f"notes-{i}").touch()
        error(run(catalog, root, "import", too_many, index), 2, b"input limit exceeded")
        preserve(index, expected)
        empty = root / "empty"
        empty.mkdir()
        success(run(catalog, root, "import", empty, index), b"")
        preserve(index, oracle({}))
        success(run(catalog, root, "stats", index), b"records=0\nrecord_bytes=0\n")

    print(f"Aevix Catalog acceptance passed ({count:,} input rows, byte-for-byte oracle)")


if __name__ == "__main__":
    main()
