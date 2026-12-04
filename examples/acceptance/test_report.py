#!/usr/bin/env python3
"""Install the locked dependency and verify the compiled Aevix Report."""
from __future__ import annotations

import argparse
import json
from pathlib import Path
import shutil
import subprocess
import tempfile


def run(binary: Path, cwd: Path, *args: str, stdin: bytes | None = None):
    return subprocess.run(
        [str(binary), *args], cwd=cwd, input=stdin, capture_output=True, timeout=120
    )


def check(result, code=0, stdout=b"", stderr=b""):
    assert result.returncode == code, (result.args, result.returncode, result.stderr)
    assert result.stdout == stdout, (result.args, result.stdout, result.stderr)
    if stderr:
        assert stderr in result.stderr, (result.args, result.stderr)
    else:
        assert not result.stderr, (result.args, result.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--aevix", type=Path, required=True)
    parser.add_argument("--aevix-pm", type=Path, required=True)
    parser.add_argument("--stress", action="store_true")
    opts = parser.parse_args()
    aevix = opts.aevix.resolve(strict=True)
    pm = opts.aevix_pm.resolve(strict=True)
    sources = Path(__file__).resolve().parents[1]
    with tempfile.TemporaryDirectory(prefix="Aevix report пример ") as tmp:
        root = Path(tmp)
        project = shutil.copytree(sources / "aevix-report", root / "aevix-report")
        library = shutil.copytree(sources / "report-format", root / "report-format")
        lock = project / "aevix.lock"
        manifest = project / "aevix.toml"
        before = lock.read_bytes(), manifest.read_bytes()
        for executable, workdir, command in [
            (pm, project, ["install", "--locked", "--offline"]),
            (aevix, library, ["test"]),
            (aevix, project, ["test"]),
            (aevix, project, ["build", "-o", "report"]),
        ]:
            result = run(executable, workdir, *command)
            assert result.returncode == 0, (command, result.stdout, result.stderr)
        assert (lock.read_bytes(), manifest.read_bytes()) == before

        config = project / "opts.json"
        def options(**fields):
            config.write_text(json.dumps(fields), encoding="utf-8")

        program = project / "report"
        options()
        rows = b"food\t120\r\n\r\nbooks\t50\nfood\t-20"
        expected = b'{"rows":3,"groups":[{"category":"food","count":2,"total_cents":100},{"category":"books","count":1,"total_cents":50}]}\n'
        (project / "in.tsv").write_bytes(rows)
        check(run(program, project, "opts.json", "in.tsv"), stdout=expected)
        check(run(program, project, "opts.json", "-", stdin=rows), stdout=expected)
        check(run(program, project, "opts.json", "in.tsv", "out.json"))
        output = project / "out.json"
        assert output.read_bytes() == expected
        check(run(program, project, "opts.json", "-", "out.json", stdin=b"food\t2\nbad\n"), 2, stderr=b"line 2:")
        assert output.read_bytes() == expected
        check(run(program, project, "opts.json", "in.tsv", "fixtures"), 2, stderr=b"cannot write")
        assert (project / "fixtures").is_dir()
        check(run(program, project, "opts.json", "missing.tsv"), 2, stderr=b"cannot open input")
        check(run(program, project, "opts.json", "-", stdin=b"x" * 4097), 2, stderr=b"line size limit")
        check(run(program, project, "opts.json", "-", stdin=b"food\t2147483648"), 2, stderr=b"signed i32")
        check(run(program, project, "opts.json", "-", stdin="еда\t1".encode()), 2, stderr=b"ASCII category")
        check(run(program, project, "opts.json", "-", stdin=b"food\t2147483647\nfood\t2147483647"),
              stdout=b'{"rows":2,"groups":[{"category":"food","count":2,"total_cents":4294967294}]}\n')
        check(run(program, project, "opts.json", "-", stdin=b""), stdout=b'{"rows":0,"groups":[]}\n')
        options(max_groups=1)
        check(run(program, project, "opts.json", "-", stdin=rows), 2, stderr=b"category count limit")
        options(amount_first=True, min_cents=10, category="food")
        check(run(program, project, "opts.json", "-", stdin=b"7\tfood\n11\tfood\n19\tbooks"),
              stdout=b'{"rows":1,"groups":[{"category":"food","count":1,"total_cents":11}]}\n')
        config.write_text('{"max_groups": null}', encoding="utf-8")
        check(run(program, project, "opts.json", "-", stdin=b""), 2, stderr=b"invalid config")
        options()
        count = 1_000_000 if opts.stress else 20_000
        check(run(program, project, "opts.json", "-", stdin=b"food\t1\n" * count),
              stdout=f'{{"rows":{count},"groups":[{{"category":"food","count":{count},"total_cents":{count}}}]}}\n'.encode())
        if opts.stress:
            check(run(program, project, "opts.json", "-", stdin=b"food\t1\n" * (count + 1)),
                  2, stderr=b"row limit exceeded")
    print("Aevix Report acceptance passed")


if __name__ == "__main__":
    main()
