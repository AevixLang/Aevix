"""Exercise typed I/O with real files and exact data/state."""
import os
import subprocess
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
CLI = ROOT / "aevix"
pytestmark = pytest.mark.skipif(os.name == "nt", reason="POSIX files")


def run(directory, body, *args):
    source = directory / "main.aev"
    source.write_text('import "std:io" as io;\n' + body, encoding="utf-8")
    result = subprocess.run(
        [CLI, "run", source, "--", *args], cwd=directory,
        capture_output=True, timeout=30, check=False,
    )
    assert result.returncode == 0, result.stderr
    assert not result.stderr, result.stderr
    return result.stdout


def test_typed_whole_file_status_exact_bytes_and_legacy(tmp_path):
    (tmp_path / "empty").write_bytes(b"")
    (tmp_path / "bytes").write_bytes(b"a\0\r\nb")
    output = run(tmp_path, """
func describe(result:Result<string,io.FsError>) {
    match(result) {
        case Result.Ok(bytes): {print len(bytes); stdout_put(bytes);}
        case Result.Err(error): {print error.operation, error.kind, error.path;}
    }
}
describe(io.read_file_result("empty",0));
describe(io.read_file_result("bytes",5));
describe(io.read_file_result("bytes",4));
describe(io.read_file_result("missing",5));
describe(io.read_file_result("bytes",-1));
let legacy = io.read_file_bounded("empty", 0);
print legacy.code;
""")
    assert output == (b"0\n5\na\0\r\nbRead Limit bytes\n"
                      b"OpenInput NotFound missing\nRead InvalidArgument bytes\n0\n")


def test_typed_line_distinguishes_blank_and_eof(tmp_path):
    (tmp_path / "records").write_bytes(b"\r\nlast\n")
    output = run(tmp_path, """
func show(result:io.ReadOutcome) {
    match(result) {
        case io.ReadOutcome.Data(bytes): {print "data", len(bytes); print bytes;}
        case io.ReadOutcome.End: {print "end";}
        case io.ReadOutcome.Failed(problem): {print problem;}
    }
}
func load():Result<bool,io.FsError> {
    let handle=io.open_input_result("records")?;
    defer file_close(handle);
    epoch { show(io.read_line_result(handle,8)); }
    epoch { show(io.read_line_result(handle,8)); }
    epoch { show(io.read_line_result(handle,8)); }
    return Result<bool,io.FsError>.Ok(true);
}
match(load()){case Result.Ok(ok):{print ok;} case Result.Err(error):{print error.kind;}}
""")
    assert output == b"data 0\n\ndata 4\nlast\nend\ntrue\n"


def test_atomic_replace_result_commit_and_failed_target(tmp_path):
    target = tmp_path / "target"
    target.write_bytes(b"old")
    blocked = tmp_path / "directory"
    blocked.mkdir()
    (blocked / "retained").write_bytes(b"retained")
    output = run(tmp_path, """
func show(result:Result<bool,io.FsError>) {
    match(result) {
        case Result.Ok(ok): {print ok;}
        case Result.Err(error): {print error.operation, error.kind;}
    }
}
show(io.replace_file_result("target","new" + "\\n"));
show(io.replace_file_result("directory","invalid"));
""")
    assert output == b"true\nCommit Io\n"
    assert target.read_bytes() == b"new\n"
    assert (blocked / "retained").read_bytes() == b"retained"
    assert not list(tmp_path.glob(".aevix-output.*"))


def test_typed_directory_has_data_end_and_limit(tmp_path):
    (tmp_path / "entries").mkdir()
    (tmp_path / "entries" / "only").touch()
    output = run(tmp_path, """
func show(result:io.ReadOutcome) {
    match(result) {
        case io.ReadOutcome.Data(bytes): {print bytes;}
        case io.ReadOutcome.End: {print "end";}
        case io.ReadOutcome.Failed(problem): {print problem;}
    }
}
func visit(cap:int):Result<bool,io.FsError> {
    let handle=io.open_directory_result("entries",cap)?;
    show(io.next_entry_result(handle));
    if (cap > 0) { show(io.next_entry_result(handle)); }
    return Result<bool,io.FsError>.Ok(dir_close(handle));
}
match(visit(1)){case Result.Ok(ok):{print ok;} case Result.Err(e):{print e.kind;}}
match(visit(0)){case Result.Ok(ok):{print ok;} case Result.Err(e):{print e.kind;}}
""")
    assert output == b"only\nend\ntrue\nLimit\ntrue\n"
