"""Result propagation preserves evaluation order, types and lexical cleanup."""
import pytest

from test_tagged_enum import BUILD, command, parse_example, run_native_examples


EXAMPLES = {
    "cleanup": ("""
enum ReadError { Missing }
func cleanup(mark:int) { print mark; }
func scan_rows(ok:bool):Result<int,ReadError> {
    print 1;
    if (ok) { return Result<int,ReadError>.Ok(42); }
    return Result<int,ReadError>.Err(ReadError.Missing);
}
func label(ok:bool):Result<string,ReadError> {
    defer cleanup(9);
    epoch {
        defer cleanup(7);
        let rows = scan_rows(ok)?;
        print rows;
    }
    return Result<string,ReadError>.Ok("finished");
}
func show(r:Result<string,ReadError>) {
    match(r){case Result.Ok(s):{print s;} case Result.Err(e):{print e;}}
}
show(label(false));
show(label(true));
""", "1\n7\n9\nMissing\n1\n42\n7\n9\nfinished\n"),
    "short-circuit": ("""
func f():Result<bool,int> { print "checked"; return Result<bool,int>.Err(7); }
func test(run:bool):Result<bool,int> {
    let v = run && f()?;
    return Result<bool,int>.Ok(v);
}
print match(test(false)){case Result.Ok(_)=>0,case Result.Err(e)=>e};
print match(test(true)){case Result.Ok(_)=>0,case Result.Err(e)=>e};
""", "0\nchecked\n7\n"),
    "source-order": ("""
func first():int { print "first"; return 1; }
func second():Result<int,int> { print "second"; return Result<int,int>.Err(8); }
func third():int { print "third"; return 3; }
func add(a:int,b:int,c:int):int { return a+b+c; }
func test():Result<int,int> {
    return Result<int,int>.Ok(add(first(), (second())?, third()));
}
print match(test()){case Result.Ok(v)=>v,case Result.Err(e)=>e};
""", "first\nsecond\n8\n"),
    "selected-match-arm": ("""
func skip():Result<int,int> { print "should not run"; return Result<int,int>.Err(9); }
func test():Result<int,int> {
    let v = match(0) {case 0=>10, default=>skip()?};
    return Result<int,int>.Ok(v);
}
print match(test()){case Result.Ok(v)=>v,case Result.Err(e)=>e};
""", "10\n"),
    "epoch-outer-error": ("""
func test(error:Result<int,string>):Result<int,string> {
    epoch {
        let v = error?;
        print v;
    }
    return Result<int,string>.Ok(1);
}
print match(test(Result<int,string>.Err("outer"))){case Result.Ok(_)=>"ok",case Result.Err(s)=>s};
""", "outer\n"),
}


def test_result_propagation_native_debug_and_optimized():
    run_native_examples(EXAMPLES)


@pytest.mark.parametrize(("code", "diagnostic"), [
    ("let n=Result<int,int>.Ok(1)?;", "requires an enclosing function returning Result"),
    ("func f():int {return Result<int,int>.Ok(1)?;}", "requires an enclosing function returning Result"),
    ("func f():Result<int,int> { let n=Option<int>.Some(1)?; return Result<int,int>.Ok(n); }",
     "requires a Result value"),
    ("func f():Result<int,u32> { let n=Result<int,int>.Ok(1)?; return Result<int,u32>.Ok(n); }",
     "must propagate exactly"),
    ("enum A { E } enum B { E } func f():Result<int,A> { "
     "let n=Result<int,B>.Err(B.E)?; return Result<int,A>.Ok(n); }",
     "must propagate exactly"),
    ("func f():Result<int,string> { epoch { let n=Result<int,string>.Err(\"a\"+\"b\")?; "
     "return Result<int,string>.Ok(n); } }",
     "cannot return an error that may reference epoch storage"),
    ("func f():Result<string,int> { epoch { let s=Result<string,int>.Ok(\"a\"+\"b\")?; "
     "return Result<string,int>.Ok(s); } }",
     "cannot return arena-allocated"),
])
def test_result_propagation_rejections(tmp_path, code, diagnostic):
    source, tree = parse_example(tmp_path, code)
    result = command(BUILD / "aevix-sema", tree, source, cwd=tmp_path)
    assert result.returncode == 1, result.stderr
    assert diagnostic.encode() in result.stderr, result.stderr
