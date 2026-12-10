"""A bounded flat record can hold a descriptive Result error."""
import pytest

from test_tagged_enum import BUILD, command, parse_example, run_native_examples


def test_record_payload_layout_and_forward_declarations():
    run_native_examples({
        "record": ("""
enum Response { Error(Failure), Value(int) }
struct Failure { kind: Kind, path:string }
enum Kind { Missing, Denied }
func read_value(ok:bool):Result<int,Failure> {
    if (ok) { return Result<int,Failure>.Ok(42); }
    return Result<int,Failure>.Err(Failure {Kind.Denied, "path with spaces"});
}
func label(ok:bool):Result<string,Failure> {
    let n=read_value(ok)?;
    return Result<string,Failure>.Ok(to_str(n));
}
func show(r:Result<string,Failure>) {
    match(r){case Result.Ok(v):{print v;} case Result.Err(e):{print e.kind, e.path;}}
}
show(label(false));
show(label(true));
let response = Response.Error(Failure {Kind.Missing, "again"});
match(response){case Response.Error(e):{print e.kind, e.path;} case Response.Value(v):{print v;}}
""", "Denied path with spaces\n42\nMissing again\n"),
    })


@pytest.mark.parametrize(("code", "diagnostic"), [
    ("struct Failure { path:string } func f():Result<int,Failure> {epoch {"
     "let n=Result<int,Failure>.Err(Failure { \"a\"+\"b\" })?;"
     "return Result<int,Failure>.Ok(n);}}", "cannot return an error that may reference epoch storage"),
    ("struct R { values:int[] } let x=Option<R>.None;", "unsupported enum payload type"),
    ("struct R { v:Option<int> } let x=Option<R>.None;", "unsupported enum payload type"),
])
def test_record_payload_limits(tmp_path, code, diagnostic):
    source, tree = parse_example(tmp_path, code)
    result = command(BUILD / "aevix-sema", tree, source, cwd=tmp_path)
    assert result.returncode == 1, result.stderr
    assert diagnostic.encode() in result.stderr, result.stderr
