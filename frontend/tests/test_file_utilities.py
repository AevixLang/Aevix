"""Run bounded binary and filesystem utility scenarios through the native CLI."""

import os

import pytest

from test_file_streams import run_stream


def test_binary_chunk_preserves_bytes_and_reports_eof(tmp_path):
    source = tmp_path / "source.bin"
    target = tmp_path / "target.bin"
    source.write_bytes(b"\x00\xff\r\n\x01\x00\x02")
    result = run_stream(tmp_path, '''
let h = file_open_checked(arg(0));
let out = file_create(arg(1));
let i = 0;
while (i < 4) {
    epoch {
        let block = file_chunk(h, 3);
        print file_status(h), len(block);
        if (file_status(h) == 0) { assert(file_put(out, block)); }
    }
    i += 1;
}
assert(file_close(h));
assert(file_close(out));
''', source, target)
    assert result.returncode == 0, result.stderr + result.stdout
    assert result.stdout.splitlines()[-4:] == ["0 3", "0 3", "0 1", "1 0"]
    assert target.read_bytes() == source.read_bytes()


@pytest.mark.skipif(os.name == "nt", reason="POSIX permission modes")
def test_input_open_errors_and_chunk_cap(tmp_path):
    source = tmp_path / "source"
    source.write_bytes(b"x")
    blocked = tmp_path / "blocked"
    blocked.write_bytes(b"x")
    blocked.chmod(0)
    try:
        result = run_stream(tmp_path, '''
import "std:io" as io;
let missing = io.open_input(arg(0));
print missing.code, missing.handle, file_open(arg(0));
let blocked = io.open_input(arg(1));
print blocked.code;
if (blocked.handle > 0) { assert(file_close(blocked.handle)); }
let src = io.open_input(arg(2));
print src.code, len(file_chunk(src.handle, 65537)), file_status(src.handle);
assert(file_close(src.handle));
''', tmp_path / "missing", blocked, source)
        assert result.returncode == 0, result.stderr + result.stdout
        expected_permission = "0" if os.geteuid() == 0 else "5"
        assert result.stdout.splitlines()[-3:] == ["4 0 0", expected_permission, "0 0 3"]
    finally:
        blocked.chmod(0o600)


@pytest.mark.skipif(os.name == "nt", reason="POSIX directory enumeration")
def test_directory_limit_is_total_and_handle_types_do_not_alias(tmp_path):
    listing = tmp_path / "listing"
    listing.mkdir()
    (listing / "one").touch()
    (listing / "два").touch()
    result = run_stream(tmp_path, '''
import "std:io" as io;
let a = io.open_directory(arg(0), 2);
print a.code, file_status(a.handle), file_close(a.handle);
let first = dir_next(a.handle);
let second = dir_next(a.handle);
print first;
print second;
print len(dir_next(a.handle)), dir_status(a.handle);
print dir_close(a.handle), dir_close(a.handle);
let b = dir_open(arg(0), 1);
print len(dir_next(b)) > 0, dir_status(b);
print len(dir_next(b)), dir_status(b);
assert(dir_close(b));
print dir_open(arg(1), 1), dir_open(arg(0), 65537);
''', listing, tmp_path / "missing")
    assert result.returncode == 0, result.stderr + result.stdout
    lines = result.stdout.splitlines()[-8:]
    assert lines[0] == "0 2 false"
    assert set(lines[1:3]) == {"one", "два"}
    assert lines[3:] == ["0 1", "true false", "true 0", "0 3", "-4 -3"]


def test_chunk_and_dir_name_cannot_escape_epoch(tmp_path):
    for operation in ("file_chunk(1, 16)", "dir_next(1)"):
        result = run_stream(tmp_path, f'''
let captured = "";
epoch {{
    captured = {operation};
}}
''', command="check")
        assert result.returncode != 0
        assert "epoch" in (result.stdout + result.stderr).lower()
