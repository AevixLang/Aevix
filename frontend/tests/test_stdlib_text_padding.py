"""Check byte-width padding and no-op fills through the native compiler."""

import os
from pathlib import Path
import subprocess


ROOT = Path(__file__).resolve().parents[2]


def test_text_padding_leaves_empty_fill_unchanged(tmp_path):
    source = tmp_path / "main.aev"
    (tmp_path / "aevix.toml").write_text(
        '[package]\nname = "padding_test"\nversion = "1.0.0"\n',
        encoding="utf-8",
    )
    source.write_text('''
        import "std:text";
        print pad_left("abc", 5, "") == "abc", pad_right("abc", 5, "") == "abc";
        print len(pad_left("", 5, "")), len(pad_right("", 5, ""));
        print pad_left("abc", 3, "-"), pad_right("abc", -1, "-");
        let left = pad_left("X", 4, "é");
        let right = pad_right("X", 4, "é");
        print left, len(left);
        print right, len(right);
        print pad_left("a", 3, "0"), pad_right("a", 3, "0");
    ''', encoding="utf-8")
    suffix = ".exe" if os.name == "nt" else ""
    cli = ROOT / f"aevix{suffix}"
    program = tmp_path / f"padding{suffix}"
    env = dict(os.environ, AEVIX_STDLIB=str(ROOT / "stdlib"))
    build = subprocess.run(
        [cli, "build", "-o", program],
        cwd=tmp_path, capture_output=True, timeout=120, env=env,
    )
    assert build.returncode == 0, (build.stdout, build.stderr)
    run = subprocess.run(
        [program], cwd=tmp_path, capture_output=True,
        encoding="utf-8", timeout=5,
    )
    assert run.returncode == 0, run.stderr
    assert run.stderr == ""
    assert run.stdout.splitlines() == [
        "true true",
        "0 0",
        "abc abc",
        "ééX 5",
        "Xéé 5",
        "00a a00",
    ]
