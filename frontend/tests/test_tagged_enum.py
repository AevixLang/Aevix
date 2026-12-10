"""Verify tagged enums through the native frontend, sema and LLVM pipeline."""
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

from llvm_support import llc_object_args


BUILD = Path(__file__).resolve().parents[2] / "backend" / "build"
OPT = shutil.which("opt") or "/opt/homebrew/opt/llvm/bin/opt"
LLC = shutil.which("llc") or "/opt/homebrew/opt/llvm/bin/llc"
CC = shutil.which("clang") or "cc"

NATIVE = {
 'basic': ('''
enum Reading { Empty, Value(int), Text(string) }
func measure(r:Reading):int {match(r){case Reading.Empty:{return 0;} case Reading.Value(v):{return v;} case Reading.Text(_):{return -1;}}}
let r = Reading.Value(8);
print measure(r), measure(Reading.Empty), measure(Reading.Text("valid"));
print match (r) { case Reading.Empty => 0, case Reading.Value(v)=>v+1, case Reading.Text(_)=>-1 };
''','8 0 -1\n9\n'),
 'once': ('''
enum ResultTest { Ok(int), Failed }
func pick(): ResultTest { print "selector"; return ResultTest.Ok(5); }
func untouched(): int { print "wrong"; return 0; }
let output = match(pick()) {
  case ResultTest.Ok(n) => n*2,
  case ResultTest.Failed => untouched()
};
print output;
''','selector\n10\n'),
 'text': ('''
enum Reading { Empty, Text(string) }
func make(t:string):Reading { return Reading.Text(t); }
let r = make("hé");
let result=match(r){case Reading.Text(s)=>s+"!", default=>"missing"};
print result;
''','hé!\n'),
 'scalar': ('''
enum V { I(i64), N(float), Empty }
let first = V.I(1234567890123);
let second = V.N(1.25);
match(first) { case V.I(n): {print n;} default: {print 0;} }
match(second) { case V.N(n): {print n;} default: {print 0;} }
''','1234567890123\n1.250000\n'),
 'shadow': ('''
enum Number { Good(i64), Empty }
let alias="outer";
let q=match(Number.Good(7131)) {case Number.Good(alias)=>alias, case Number.Empty=>to_i64(0)};
print q+1,alias;
''','7132 outer\n'),
 'alias': ('''
import "provider.aev" as lib;
let r = lib.Reading.Value(17);
print match(r){case lib.Reading.Value(n)=>n, case lib.Reading.Empty=>0};
let other=lib.make(4);
print match(other){case lib.Reading.Value(n)=>n, case lib.Reading.Empty=>0};
''','17\n4\n'),
 'defer': ('''
enum Response { Value(int), Empty }
func finish(n: int) { print n; }
func unpack(r: Response): int {
    match (r) {
        case Response.Value(n): { defer finish(n+1); return n+10; }
        case Response.Empty: { return 0; }
    }
}
print unpack(Response.Value(3));
print unpack(Response.Empty);
''','4\n13\n0\n'),
 'classic': ('''
enum Color { Red, Green }
let value=Color.Green;
print value;
print match(value){case Color.Red=>1,case Color.Green=>2};
''','Green\n2\n'),
}

base = 'enum R { Value(int), Empty }\n'
AGGREGATES = {
 'forward':('func f(x:R):int {return match(x){case R.Value(n)=>n,default=>0};}\n'+base+'print f(R.Value(9));','9\n'),
 'struct':(base+'struct S { r:R }\nlet s=S{r:R.Value(5)}; print match(s.r){case R.Value(n)=>n,default=>0};','5\n'),
 'fixed':(base+'let a:R[2]=[R.Empty,R.Value(5)]; print match(a[1]){case R.Value(n)=>n,default=>0};','5\n'),
 'ref':(base+'func set(x:ref R){x=R.Value(5);}\nlet q=R.Empty; set(ref q); print match(q){case R.Value(n)=>n,default=>0};','5\n'),
 'result-snapshot':(base+'func f(x:R,y:R):int {return match(x){case R.Value(n)=>n,default=>0};} func change(a:ref R):R {a=R.Value(7);return R.Empty;} let r=R.Value(5); print f(r,change(ref r));','5\n'),
 'volume-loops':(base+'let out=0; for(let i=0;i<100;i+=1){let v=R.Value(i);out+=match(v){case R.Value(n)=>n,default=>0};} print out;','4950\n'),
 'slice':('enum R { Value(int[]), Empty } let a:int[]=[7,5]; let r=R.Value(a); print match(r){case R.Value(xs)=>xs[1],default=>0};','5\n'),
 'slice-string':('enum R { Value(string[]), Empty } let a:string[]=["one","two"]; print match(R.Value(a)){case R.Value(vals)=>vals[1],default=>"other"};','two\n'),
 'slice-shadow':('enum R { Value(int[]), Empty } let a:int[]=[7,5]; let outer:i64[]=[to_i64(8)]; let r=R.Value(a); print match(r){case R.Value(outer)=>outer[1],default=>0}; print outer[0];','5\n8\n'),
 'scalar-shadows-slice':(base+'let outer:int[]=[8]; let r=R.Value(5); print match(r){case R.Value(outer)=>outer,default=>0}; print outer[0];','5\n8\n'),
 'record-declared-first':('struct S { r:R }\n'+base+'let s=S{r:R.Value(5)}; print match(s.r){case R.Value(n)=>n,default=>0};','5\n'),
 'joined-record':(base+'let x=match(1){case 1=>R.Value(5),default=>R.Empty};print match(x){case R.Value(n)=>n,default=>0};','5\n'),
}

UNIT_ENUMS = {
    "forward-error-kind": ('''
enum Outcome { Err(Failure), Ok(int) }
enum Failure { Missing, Denied }
let r=Outcome.Err(Failure.Missing);
print match(r){case Outcome.Err(code)=>match(code){case Failure.Missing=>1,case Failure.Denied=>2},case Outcome.Ok(n)=>n};
''', "1\n"),
    "existing-unit-display": ('''
enum Failure { Missing, Denied }
enum Outcome { Err(Failure), Ok(int) }
let r=Outcome.Err(Failure.Denied);
match(r){case Outcome.Err(code):{print code;} case Outcome.Ok(n):{print n;}}
''', "Denied\n"),
    "imported-kind": ('''
import "provider.aev" as lib;
let r=lib.failed();
print match(r){case lib.Outcome.Err(code)=>match(code){case lib.Failure.Missing=>1,case lib.Failure.Denied=>2},case lib.Outcome.Ok(n)=>n};
''', "2\n"),
}

UNIT_ENUM_ERRORS = {
    "unknown": ("enum Envelope { Err(Unknown) }", "unsupported enum payload type"),
    "nested": ("enum Envelope { Err(Other) } enum Other { Item(int) }", "unsupported enum payload type"),
    "recursive": ("enum Envelope { Nested(Envelope) }", "unsupported enum payload type"),
    "wrong-nominal": (
        "enum A { Item } enum B { Item } enum Envelope { Err(A) } let x=Envelope.Err(B.Item);",
        "enum constructor payload type mismatch",
    ),
    "numeric-not-an-enum": (
        "enum A { Item } enum Envelope { Err(A) } let x=Envelope.Err(0);",
        "enum constructor payload type mismatch",
    ),
}


STATIC = {
 'expr': ('let r=Reading.Value(8); let n=match(r){case Reading.Empty=>0, case Reading.Value(v)=>v+1, case Reading.Text(_)=>-1}; print n;', ''),
 'stmt': ('func read(r:Reading):int {match(r){case Reading.Empty:{return 0;} case Reading.Value(v):{return v;} case Reading.Text(_):{return -1;}}}', ''),
 'missing': ('let r=Reading.Empty; print match(r){case Reading.Empty=>0, case Reading.Value(x)=>x};','missing variant'),
 'duplicate': ('let r=Reading.Empty; print match(r){case Reading.Value(a)=>a, case Reading.Value(b)=>b, default=>0};','duplicate case'),
 'nominal': ('enum Other { Value(int) } let r=Reading.Empty; print match(r){case Other.Value(x)=>x, default=>0};','requires a variant of Reading'),
 'not-binding': ('let r=Reading.Empty; print match(r){case Reading.Value(4)=>5, default=>0};','exactly one binding'),
 'leak-binding': ('let r=Reading.Empty; let n=match(r){case Reading.Value(x)=>x, default=>0}; print x;', 'undefined variable'),
 'shadow': ('let x="outside"; let r=Reading.Value(3); let n=match(r){case Reading.Value(x)=>x+1, default=>0}; print x+"!";',''),
 'scope-escape': ('let out="safe"; epoch {let r=Reading.Text("a"+"!"); out=match(r){case Reading.Text(s)=>s, default=>"other"};}', 'outside its epoch'),
 'scalar-safe': ('let out=0; epoch {let r=Reading.Value(4); out=match(r){case Reading.Value(n)=>n, default=>0};}', ''),
 'bad-return': ('func text(n:int):string {epoch {let r=Reading.Text("a"+"!"); return match(r){case Reading.Text(s)=>s, default=>"other"};}}', 'cannot return arena-allocated'),
 'aggregate-print': ('print Reading.Value(4);','print enum payloads through match'),
 'aggregate-compare': ('print Reading.Value(4)==Reading.Value(4);','compare enum payloads through match'),
 'print-struct': ('struct S { item:Reading } let s=S{item:Reading.Text("demo")}; print s;', 'print enum payloads through match'),
 'print-fixed': ('let a:Reading[1]=[Reading.Empty]; print a;', 'print enum payloads through match'),
 'print-slice': ('let a:Reading[]=[Reading.Empty]; print a;', 'print enum payloads through match'),
 'compare-array': ('let a:Reading[1]=[Reading.Empty]; print a==a;', 'compare enum payloads through match'),
 'default': ('let r=Reading.Text("a"); let v=match(r){case Reading.Text(s)=>s, default=>"other"};', ''),
}


def command(*args, cwd):
    return subprocess.run(
        args, cwd=cwd, capture_output=True, timeout=30, check=False,
    )


def success(*args, cwd):
    result = command(*args, cwd=cwd)
    assert result.returncode == 0, (args, result.stderr.decode(errors="replace"))
    assert not result.stderr, (args, result.stderr.decode(errors="replace"))
    return result.stdout


def parse_example(directory, code):
    source = directory / "main.aev"
    tree = directory / "main.json"
    source.write_text(code, encoding="utf-8")
    suffix = ".exe" if os.name == "nt" else ""
    success(BUILD / ("aevix-frontend" + suffix), source, "-o", tree, cwd=directory)
    return source, tree


def test_tagged_enum_semantics():
    for name, (body, diagnostic) in STATIC.items():
        with tempfile.TemporaryDirectory() as work:
            directory = Path(work)
            source, tree = parse_example(directory,
                "enum Reading { Empty, Value(int), Text(string) }\n" + body)
            result = command(BUILD / "aevix-sema", tree, source, cwd=directory)
            assert result.returncode == bool(diagnostic), (name, result.stderr)
            assert diagnostic.encode() in result.stderr, (name, result.stderr)


def run_native_examples(examples):
    for name, (code, expected) in examples.items():
        with tempfile.TemporaryDirectory() as work:
            directory = Path(work)
            (directory / "provider.aev").write_text(
                "enum Reading { Value(int), Empty }\n"
                "func make(n:int): Reading {return Reading.Value(n);}\n"
                "enum Outcome { Err(Failure), Ok(int) }\n"
                "enum Failure { Missing, Denied }\n"
                "func failed(): Outcome {return Outcome.Err(Failure.Denied);}\n",
                encoding="utf-8",
            )
            source, tree = parse_example(directory, code)
            success(BUILD / "aevix-sema", tree, source, cwd=directory)
            ir = directory / "main.ll"
            optimized = directory / "main.opt.ll"
            obj = directory / "main.o"
            executable = directory / "program"
            ir.write_bytes(success(BUILD / "aevix-backend", tree, source, cwd=directory))
            for mode in ("O0", "O2"):
                success(OPT, "-passes=verify,default<" + mode + ">,verify",
                        "-S", ir, "-o", optimized, cwd=directory)
                success(*llc_object_args(LLC, optimized, obj), cwd=directory)
                flags = ["-pthread"] if sys.platform.startswith("linux") else []
                success(CC, obj, BUILD / "runtime.o", *flags, "-lm", "-o",
                        executable, cwd=directory)
                assert success(executable, cwd=directory) == expected.encode(), (name, mode)


def test_tagged_enum_native_basics():
    run_native_examples(NATIVE)


def test_tagged_enum_native_aggregates():
    run_native_examples(AGGREGATES)


def test_tagged_enum_unit_payloads():
    run_native_examples(UNIT_ENUMS)


def test_tagged_enum_rejects_unsupported_nominals():
    for name, (code, diagnostic) in UNIT_ENUM_ERRORS.items():
        with tempfile.TemporaryDirectory() as work:
            directory = Path(work)
            source, tree = parse_example(directory, code)
            result = command(BUILD / "aevix-sema", tree, source, cwd=directory)
            assert result.returncode == 1, (name, result.stderr)
            assert diagnostic.encode() in result.stderr, (name, result.stderr)
