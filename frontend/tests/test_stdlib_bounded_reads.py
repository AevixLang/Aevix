"""A bounded read distinguishes empty and failed without changing old wrappers."""
from pathlib import Path
import os
import subprocess

ROOT = Path(__file__).resolve().parents[2]
CLI = Path(os.environ.get("AEVIX_TEST_CLI", ROOT / "aevix"))

SOURCE = '''
import "std:io" as io;
let content = io.read_file_bounded(arg(0), 5);
print content.code, len(content.data), byte_at(content.data, 1);
let empty = io.read_file_bounded(arg(1), 0);
print empty.code, len(empty.data);
let missing = io.read_file_bounded(arg(2), 5);
print missing.code, len(missing.data);
let too_long = io.read_file_bounded(arg(0), 4);
print too_long.code, len(too_long.data);
let invalid = io.read_file_bounded(arg(2), -1);
print invalid.code, len(invalid.data);
let input = io.read_stdin_bounded(4);
print input.code, len(input.data), byte_at(input.data, 1);
let eof = io.read_stdin_bounded(0);
print eof.code, len(eof.data);
'''

def test_bounded_file_and_stdin(tmp_path):
    (tmp_path / "main.aev").write_text(SOURCE, encoding="utf-8")
    (tmp_path / "aevix.toml").write_text('[build]\nentry = "main.aev"\n', encoding="utf-8")
    full, empty, missing = (tmp_path / n for n in ("full", "empty", "missing"))
    full.write_bytes(b"a\0\r\nb")
    empty.write_bytes(b"")
    exe = tmp_path / ("probe.exe" if os.name == "nt" else "probe")
    for mode in ([], ["--sos"]):
        p = subprocess.run([CLI, "build", *mode, "-o", exe], cwd=tmp_path, capture_output=True, timeout=60)
        assert p.returncode == 0, p.stderr
        r = subprocess.run([exe, full, empty, missing], input=b"a\0\r\n", capture_output=True, timeout=10)
        assert (r.returncode, r.stdout, r.stderr) == (
            0, b"0 5 0\n0 0\n4 0\n3 0\n2 0\n0 4 0\n0 0\n", b"",
        )
