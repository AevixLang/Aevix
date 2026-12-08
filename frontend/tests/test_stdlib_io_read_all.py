"""Exercise std:io.read_all with byte streams, line reads and stdin handles."""

import os
from pathlib import Path
import subprocess


ROOT = Path(__file__).resolve().parents[2]


def test_read_all_preserves_bytes_and_releases_stdin(tmp_path):
    source = tmp_path / "main.aev"
    source.write_text('''
        import "std:io" as io;
        if (arg(0) == "borrowed") {
            let held = file_stdin();
            assert(held > 0);
            assert(len(io.read_all()) == 0);
            assert(file_close(held));
        }
        if (arg(0) == "after-line") {
            assert(len(io.read_line()) > 0);
        }
        assert(stdout_put(io.read_all()));
        assert(len(io.read_all()) == 0);
        let reopened = file_stdin();
        assert(reopened > 0);
        assert(file_close(reopened));
    ''', encoding="utf-8")
    (tmp_path / "aevix.toml").write_text(
        '[package]\nname = "stdin_corpus"\nversion = "1.0.0"\n', encoding="utf-8",
    )
    cases = [
        ("direct", b"", b""),
        ("direct", b"\n", b"\n"),
        ("direct", b"\nfirst\n\nlast", b"\nfirst\n\nlast"),
        ("direct", b"last", b"last"),
        ("direct", b"first\r\n\r\nlast\r\n", b"first\r\n\r\nlast\r\n"),
        ("direct", b"a\x00b\n", b"a\x00b\n"),
        ("direct", bytes(range(256)) * 40, bytes(range(256)) * 40),
        ("after-line", b"first\n\nlast", b"\nlast"),
        ("borrowed", b"borrow remains\n\nthen free", b"borrow remains\n\nthen free"),
    ]
    suffix = ".exe" if os.name == "nt" else ""
    cli = ROOT / f"aevix{suffix}"
    env = dict(os.environ, AEVIX_STDLIB=str(ROOT / "stdlib"), AEVIX_OBJECT_CACHE="0")
    env.pop("AEVIX_SOS", None)
    for name, flags in (("normal", []), ("sos", ["--sos"])):
        program = tmp_path / f"stdin_{name}{suffix}"
        built = subprocess.run(
            [cli, "build", *flags, "-o", program], cwd=tmp_path,
            env=env, capture_output=True, timeout=90,
        )
        assert built.returncode == 0, (name, built.stdout, built.stderr)
        for mode, data, expected in cases:
            result = subprocess.run(
                [program, mode], input=data, capture_output=True, timeout=10,
            )
            assert (result.returncode, result.stdout, result.stderr) == (
                0, expected, b"",
            ), (name, mode, len(data), result)
