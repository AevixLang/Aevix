from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[2]
CLI = ROOT / "aevix"


def run_stream(tmp_path, source, *args, command="run"):
    filename = tmp_path / "main.aev"
    filename.write_text(source)
    return subprocess.run(
        [str(CLI), command, str(filename), *map(str, args)],
        cwd=tmp_path, text=True, capture_output=True, timeout=30,
    )


def test_stream_handle_status_and_stderr(tmp_path):
    p = tmp_path / "records.txt"
    p.write_bytes(b"abc\r\n\nlast")
    out = tmp_path / "report.txt"
    r = run_stream(tmp_path, """
let h = file_open(arg(0));
let missing = file_open(arg(1));
print missing, file_status(missing);
for i in 0..<4 {
    epoch {
        let s = file_next(h, 4);
        print file_status(h), len(s), s;
    }
}
print file_close(h), file_close(h);
let w = file_create(arg(2));
print file_put(w, "a"), file_put(w, "bc"), file_close(w);
print stderr_line("support");
""", p, tmp_path / "missing", out)
    assert r.returncode == 0, r.stderr + r.stdout
    assert [s.rstrip() for s in r.stdout.splitlines()[-8:]] == [
        "0 2", "0 3 abc", "0 0", "0 4 last", "1 0", "true false",
        "true true true", "true",
    ]
    assert r.stderr == "support\n"
    assert out.read_bytes() == b"abc"


def test_limit_is_terminal_and_handles_not_reused(tmp_path):
    p = tmp_path / "records.txt"
    p.write_bytes(b"abcd\nok")
    r = run_stream(tmp_path, """
let h = file_open(arg(0));
let data = file_next(h, 3);
print len(data), file_status(h);
let stopped = file_next(h, 20);
print len(stopped), file_status(h);
print file_close(h);
let h2 = file_open(arg(0));
print h != h2, file_status(h), file_close(h2);
""", p)
    assert r.returncode == 0, r.stderr + r.stdout
    assert r.stdout.splitlines()[-4:] == ["0 3", "0 3", "true", "true 2 true"]


def test_stream_call_types_rejected(tmp_path):
    r = run_stream(tmp_path, 'print file_next(1, "wrong");\n', command="check")
    assert r.returncode != 0
    assert "file_next() argument 2 must be int" in r.stderr + r.stdout


def test_stream_string_cannot_escape_epoch(tmp_path):
    r = run_stream(tmp_path, '''
let h = file_open("dummy");
let line = "";
epoch {
    line = file_next(h, 4);
}
''', command="check")
    assert r.returncode != 0, r.stdout + r.stderr
    assert "epoch" in (r.stdout + r.stderr).lower()
