"""Verify atomic output through compiled Aevix programs."""

import os
import stat

import pytest

from test_file_streams import run_stream


pytestmark = pytest.mark.skipif(os.name == "nt", reason="atomic output is POSIX only")


def assert_no_stage(directory):
    assert not list(directory.glob(".aevix-output.*"))
    assert not list(directory.glob(".aevix-stage.*"))


def test_atomic_output_keeps_old_contents_until_commit(tmp_path):
    target = tmp_path / "report.tsv"
    target.write_bytes(b"old")
    target.chmod(0o644)
    result = run_stream(tmp_path, r'''
let h = file_atomic_open(arg(0));
print h > 0;
print file_put(h, "one");
epoch {
    print file_put(h, "\ttwo\n");
}
print read(arg(0));
print file_atomic_commit(h), file_atomic_commit(h), file_close(h);
''', target.name)
    assert result.returncode == 0, result.stderr + result.stdout
    assert result.stdout.splitlines()[-5:] == [
        "true", "true", "true", "old", "true false false",
    ]
    assert target.read_bytes() == b"one\ttwo\n"
    assert stat.S_IMODE(target.stat().st_mode) & 0o077 == 0
    assert_no_stage(tmp_path)


def test_close_and_normal_exit_discard_output(tmp_path):
    old = tmp_path / "keep.tsv"
    old.write_bytes(b"unchanged")
    result = run_stream(tmp_path, r'''
let first = file_atomic_open(arg(0));
print file_put(first, "discard me"), file_close(first);
let second = file_atomic_open(arg(1));
print file_put(second, "also discard me");
exit(9);
''', old, "never.tsv")
    assert result.returncode == 9, result.stderr + result.stdout
    assert result.stdout.splitlines()[-2:] == ["true true", "true"]
    assert old.read_bytes() == b"unchanged"
    assert not (tmp_path / "never.tsv").exists()
    assert_no_stage(tmp_path)


def test_failed_rename_consumes_staged_handle_not_normal_handle(tmp_path):
    directory = tmp_path / "results"
    directory.mkdir()
    (directory / "keep.txt").write_bytes(b"unchanged")
    result = run_stream(tmp_path, r'''
let h = file_atomic_open("results");
print file_put(h, "must not replace a directory");
print file_atomic_commit(h), file_close(h), file_status(h);
let normal = file_create("normal.tsv");
print file_atomic_commit(normal), file_put(normal, "ok"), file_close(normal);
''')
    assert result.returncode == 0, result.stderr + result.stdout
    assert result.stdout.splitlines()[-3:] == [
        "true", "false false 2", "false true true",
    ]
    assert (directory / "keep.txt").read_bytes() == b"unchanged"
    assert (tmp_path / "normal.tsv").read_bytes() == b"ok"
    assert_no_stage(tmp_path)


def test_atomic_replace_replaces_symlink_not_its_referent(tmp_path):
    referent = tmp_path / "original.tsv"
    referent.write_bytes(b"untouched")
    target = tmp_path / ".aevix-output.final"
    target.symlink_to(referent.name)
    result = run_stream(tmp_path, r'''
let h = file_atomic_open(arg(0));
print file_put(h, "new"), file_atomic_commit(h);
''', target.name)
    assert result.returncode == 0, result.stderr + result.stdout
    assert result.stdout.splitlines()[-1] == "true true"
    assert not target.is_symlink()
    assert target.read_bytes() == b"new"
    assert referent.read_bytes() == b"untouched"
    assert {path.name for path in tmp_path.glob(".aevix-*")} == {target.name}


def test_atomic_open_validates_path(tmp_path):
    result = run_stream(tmp_path, r'''
print file_atomic_open(""), file_atomic_open(".");
print file_atomic_open("missing/results.tsv");
let path = new u8[3];
path[0] = to_u8(97);
path[1] = to_u8(0);
path[2] = to_u8(98);
print file_atomic_open(string_from_bytes(path, 3));
''')
    assert result.returncode == 0, result.stderr + result.stdout
    assert result.stdout.splitlines()[-3:] == ["0 0", "0", "0"]
    assert_no_stage(tmp_path)


@pytest.mark.parametrize(("statement", "error"), [
    ('file_atomic_open(1);', "file_atomic_open() argument 1 must be a string"),
    ('file_atomic_commit("bad");', "file_atomic_commit() argument 1 must be int"),
    ('file_atomic_commit();', "file_atomic_commit() expects one argument"),
])
def test_atomic_output_type_errors(tmp_path, statement, error):
    result = run_stream(tmp_path, statement, command="check")
    assert result.returncode != 0
    assert error in result.stderr + result.stdout
