"""Built-in Result and Option instantiate ordinary, nominal tagged layouts."""
import json

import pytest

from test_tagged_enum import BUILD, command, parse_example, run_native_examples, success


EXAMPLES = {
    "round-trip": ("""
enum ReadError { Missing, Truncated }
func open(flag:bool):Result<int, ReadError> {
    if (flag) { return Result<int,ReadError>.Ok(42); }
    return Result<int,ReadError>.Err(ReadError.Missing);
}
func show(r:Result<int,ReadError>) {
    match(r) {
        case Result.Ok(n): {print n;}
        case Result.Err(e): {print e;}
    }
}
show(open(true));
show(open(false));
""", "42\nMissing\n"),
    "option-none-and-slice": ("""
let labels:string[]=["alpha","beta"];
let present = Option<string[]>.Some(labels);
let absent:Option<string[]> = Option<string[]>.None;
print match(present){case Option.Some(s)=>s[1],case Option.None=>"-"};
print match(absent){case Option.Some(s)=>s[1],case Option.None=>"-"};
""", "beta\n-\n"),
    "old-name-comparison": ("""
let Option=2;
let Result=7;
print Option < Result;
print Result > Option;
""", "true\ntrue\n"),
    "different-carriers": ("""
enum Failure { Missing }
func one(v:int):Result<int,Failure> {return Result<int,Failure>.Ok(v);}
func two(r:Result<int,Failure>):Result<string,Failure> {
    match(r) {
        case Result.Ok(n): {return Result<string,Failure>.Ok(to_str(n));}
        case Result.Err(e): {return Result<string,Failure>.Err(e);}
    }
}
print match(two(one(17))) {case Result.Ok(s)=>s,case Result.Err(_)=>"error"};
""", "17\n"),
}


def test_builtin_sum_native_debug_and_optimized():
    run_native_examples(EXAMPLES)


def test_builtin_sum_instantiates_once(tmp_path):
    _, tree = parse_example(tmp_path, """
let a:Option<int> = Option<int>.None;
let b = Option<int>.Some(5);
let c = Option<bool>.Some(false);
""")
    ast = json.loads(tree.read_text())
    generated = [node for node in ast["body"]
                 if node["type"] == "EnumDecl" and node["name"].startswith("$")]
    assert len(generated) == 2
    assert {node["variants"][1]["payloadType"] for node in generated} == {"int", "bool"}


def test_builtin_sum_keeps_qualified_error_type(tmp_path):
    (tmp_path / "provider.aev").write_text("""
enum Failure { Missing, Closed }
func load(): Result<int,Failure> {return Result<int,Failure>.Err(Failure.Closed);}
""")
    source, tree = parse_example(tmp_path, """
import "provider.aev" as io;
let outcome: Result<int,io.Failure> = io.load();
print match(outcome){case Result.Ok(_)=>"success",case Result.Err(e)=>
    match(e){case io.Failure.Missing=>"missing",case io.Failure.Closed=>"closed"}};
""")
    success(BUILD / "aevix-sema", tree, source, cwd=tmp_path)
    cli = BUILD.parents[1] / "aevix"
    assert success(cli, "run", source, cwd=tmp_path) == b"closed\n"


@pytest.mark.parametrize(("code", "diagnostic"), [
    ("let x:Option<i64> = Option<int>.Some(1);", "let initialiser type mismatch"),
    ("let x=Option<int>.Some(true);", "enum constructor payload type mismatch"),
    ("let x=Option<int>.None;", ""),
    ("let x=Option<int>.Some(1);print match(x){case Option.Some(n)=>n};",
     "non-exhaustive match on Option<int>"),
    ("let x=Option<int>.Some(1);print match(x){case Result.Ok(n)=>n,default=>0};",
     "requires a variant of Option<int>"),
    ("let x=Option<int>.Some(1);print match(x){case Option<i64>.Some(n)=>0,default=>0};",
     "requires a variant of Option<int>"),
    ("func f():Result<int,bool>{return Result<int,bool>.Ok(1);} f();", "unused Result"),
    ("enum A { X } enum B { X } let v=Result<int,A>.Err(B.X);",
     "enum constructor payload type mismatch"),
    ("func f(x:Option<string>):string {epoch {let s = Option<string>.Some(\"x\"+\"y\");"
     "return match(s){case Option.Some(v)=>v, case Option.None=>\"\"};}}",
     "cannot return arena-allocated"),
])
def test_builtin_sum_type_rules(tmp_path, code, diagnostic):
    source, tree = parse_example(tmp_path, code)
    result = command(BUILD / "aevix-sema", tree, source, cwd=tmp_path)
    assert result.returncode == bool(diagnostic), result.stderr
    assert diagnostic.encode() in result.stderr, result.stderr


@pytest.mark.parametrize("code", [
    "let x:Option<int,int> = whatever;",
    "let x:Result<int> = whatever;",
    "let x:Option<Option<int>> = whatever;",
])
def test_builtin_sum_rejects_bad_type_syntax(tmp_path, code):
    p = tmp_path / "main.aev"
    p.write_text(code)
    result = command(BUILD / "aevix-frontend", p, "-o", tmp_path / "out.json", cwd=tmp_path)
    assert result.returncode == 1, result.stderr
    assert b"Parse error" in result.stderr
