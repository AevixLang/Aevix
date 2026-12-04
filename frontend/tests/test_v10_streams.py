"""Native bounded input and atomic output contracts."""

from pathlib import Path
import os
import subprocess

import pytest

from test_arrays import run_and_capture


def test_bounded_stdin_and_exact_stdout():
    ec, out, err = run_and_capture('''
        let h = file_stdin();
        print h > 0, file_stdin() == 0;
        let line = file_next(h, 5);
        print line, file_status(h);
        let blank = file_next(h, 5);
        print len(blank), file_status(h);
        let limit = file_next(h, 5);
        print len(limit), file_status(h);
        print file_close(h), file_status(h);
        assert(stdout_put("exact"));
        assert(stdout_put("-bytes\\n"));
    ''', stdin="hi\r\n\nabcdef\n")
    assert ec == 0, err
    assert out == ["true true", "hi 0", "0 0", "0 3", "true 2", "exact-bytes"]


@pytest.mark.skipif(os.name == "nt", reason="file_replace requires POSIX rename")
def test_atomic_output_and_bounded_contents(tmp_path):
    target = tmp_path / "target"
    existing = tmp_path / "existing"
    existing.mkdir()
    target.write_text("old", encoding="utf-8")
    ec, out, err = run_and_capture('''
        let path = arg(0);
        print file_replace(path, "one\\ntwo");
        let h1 = file_open(path);
        let exact = file_contents(h1, 7);
        print len(exact), byte_at(exact, 3), file_status(h1), file_close(h1);
        let h2 = file_open(path);
        let over = file_contents(h2, 6);
        print len(over), file_status(h2), file_close(h2);
        print file_replace(arg(1), "cannot replace a directory");
        print file_replace(path, "");
        let h3 = file_open(path);
        print len(file_contents(h3, 0)), file_status(h3), file_close(h3);
        let bad = file_open(path);
        print len(file_contents(bad, -1)), file_status(bad), file_close(bad);
    ''', args=(str(target), str(existing)))
    assert ec == 0, err
    assert out == ["true", "7 10 0 true", "0 3 true", "false", "true", "0 0 true", "0 2 true"]
    assert target.read_bytes() == b""
    assert existing.is_dir()
    assert set(p.name for p in tmp_path.iterdir()) == {"target", "existing"}


def test_typed_stream_and_bytes_builtins_reject_wrong_arguments(tmp_path):
    repo = Path(__file__).resolve().parents[2]
    src = tmp_path / "invalid.aev"
    src.write_text('''
        file_stdin(1);
        stdout_put(1);
        file_replace("name", 1);
        file_contents("handle", 3);
        string_from_bytes("not an array", 1);
    ''', encoding="utf-8")
    result = subprocess.run([repo / "aevix", "check", src], text=True, capture_output=True)
    assert result.returncode != 0
    for diagnostic in (
        "file_stdin() expects no arguments",
        "stdout_put() argument 1 must be a string",
        "file_replace() argument 2 must be a string",
        "file_contents() argument 1 must be int",
        "string_from_bytes() first argument must be u8[]",
    ):
        assert diagnostic in result.stderr
