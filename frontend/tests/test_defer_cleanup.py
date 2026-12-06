"""Defer captures values now and cleans up on every lexical exit."""

from pathlib import Path
import re
import subprocess

import pytest

ROOT = Path(__file__).resolve().parents[2]
CLI = ROOT / "aevix"


def build(tmp, source, mode="debug", flags=()):
    (tmp / "main.aev").write_text(source, encoding="utf-8")
    (tmp / "aevix.toml").write_text(
        '[package]\nname = "defer_demo"\nversion = "0.1.0"\n[build]\nentry = "main.aev"\n',
        encoding="utf-8",
    )
    out = tmp / "defer_demo"
    result = subprocess.run(
        [CLI, "build", "--mode", mode, "-o", out, *flags],
        cwd=tmp, capture_output=True, text=True, timeout=60,
    )
    return result, out


def run(tmp, source, mode="debug", args=(), flags=()):
    result, binary = build(tmp, source, mode, flags)
    assert result.returncode == 0, result.stderr
    return subprocess.run([binary, *args], cwd=tmp, capture_output=True, text=True, timeout=30)


@pytest.mark.parametrize(("mode", "flags"), [("debug", ()), ("release", ()), ("release", ("--sos",))])
def test_scopes_and_eager_scalar_capture(tmp_path, mode, flags):
    result = run(tmp_path, """
func mark(x: int) { print x; }
func pair(x: int, y: int) { print x + y; }
func say(x: int): int { print x; return x; }
func f(): int {
    let v = 5;
    defer mark(v);
    v = 99;
    defer pair(say(1), say(2));
    if (false) { defer mark(900); }
    match (v) {
        case 0 => { defer mark(901); }
        default => { defer mark(6); print 7; }
    }
    hot { defer mark(8); print 9; }
    return say(10);
}
defer mark(40);
print f();
""", mode, flags=flags)
    assert (result.returncode, result.stdout, result.stderr) == (
        0, "1\n2\n7\n6\n9\n8\n10\n3\n5\n10\n40\n", "",
    )


@pytest.mark.parametrize("mode", ["debug", "release"])
def test_loop_exits_run_only_exited_frames(tmp_path, mode):
    result = run(tmp_path, """
func mark(x: int) { print x; }
func loops() {
    defer mark(40);
    let i = 0;
    while (i < 9) {
        i += 1;
        defer mark(i);
        epoch {
            defer mark(i + 10);
            if (i == 1) { continue; }
            break;
        }
    }
    for j in 0..<4 {
        defer mark(20 + j);
        if (j == 0) { continue; }
        break;
    }
    for k in [3, 4] {
        defer mark(30 + k);
        if (k == 3) { continue; }
        break;
    }
    for (let l = 0; l < 4; l += 1) {
        defer mark(50 + l);
        if (l == 0) { continue; }
        break;
    }
}
loops();
""", mode)
    assert (result.returncode, result.stdout, result.stderr) == (
        0, "11\n1\n12\n2\n20\n21\n33\n34\n50\n51\n40\n", "",
    )


def test_native_file_handles_are_closed_after_many_early_exits(tmp_path):
    path = tmp_path / "input.txt"
    path.write_text("available\n", encoding="utf-8")
    result = run(tmp_path, """
let path = arg(0);
for i in 0..<5000 {
    epoch {
        let handle = file_open(path);
        if (handle == 0) { exit(2); }
        defer file_close(handle);
        continue;
    }
}
print 42;
""", "release", (path,))
    assert (result.returncode, result.stdout, result.stderr) == (0, "42\n", "")


def test_deferred_close_discards_atomic_output(tmp_path):
    path = tmp_path / "destination.txt"
    path.write_bytes(b"old")
    result = run(tmp_path, """
func work(path: string): int {
    let handle = file_atomic_open(path);
    if (handle == 0) { return 1; }
    defer file_close(handle);
    if (!file_put(handle, "bad")) { return 2; }
    return 3;
}
print work(arg(0));
""", "debug", (path,))
    assert (result.returncode, result.stdout, result.stderr) == (0, "3\n", "")
    assert path.read_bytes() == b"old"
    assert list(tmp_path.glob(".aevix-*")) == []


def test_imported_callees_and_legacy_defer_identifier(tmp_path):
    (tmp_path / "cleanup.aev").write_text("""
func local(x: int) { print x; }
func entry() { defer local(2); print 1; }
""", encoding="utf-8")
    result = run(tmp_path, """
import "cleanup.aev" as c;
func defer(x: int) { print x; }
defer(4);
defer c.local(3);
c.entry();
""")
    assert (result.returncode, result.stdout, result.stderr) == (0, "4\n1\n2\n3\n", "")


@pytest.mark.parametrize(("source", "message"), [
    ("defer missing();", "undefined function"),
    ("let x = 1; defer x;", "defer requires a direct function call"),
    ("defer exit(1);", "defer requires a declared void function or file_close"),
    ("func assert(x: int) {} defer assert(1);", "defer requires a declared void function or file_close"),
    ("func f(s: string) {} defer f(\"text\");", "numeric or bool and passed by value"),
    ("func f(v: ref int) {} let x = 1; defer f(x);", "numeric or bool and passed by value"),
    ("func f(): int { return 1; } defer f();", "defer requires a declared void function or file_close"),
])
def test_invalid_defer(tmp_path, source, message):
    result, _ = build(tmp_path, source)
    assert result.returncode != 0
    assert message in result.stderr, result.stderr

def test_nested_epoch_restore_is_interleaved_with_deferred_calls(tmp_path):
    source = tmp_path / "epochs.aev"
    source.write_text("""
func mark(x: int) { print x; }
func run(): int {
    epoch {
        defer mark(10);
        epoch {
            defer mark(20);
            return 42;
        }
    }
}
print run();
""", encoding="utf-8")
    ast = tmp_path / "ast.json"
    native = ROOT / "backend" / "build"
    frontend = subprocess.run(
        [native / "aevix-frontend", source, "-o", ast],
        capture_output=True, text=True, timeout=30,
    )
    assert frontend.returncode == 0, frontend.stderr
    backend = subprocess.run(
        [native / "aevix-backend", ast, source],
        capture_output=True, text=True, timeout=30,
    )
    assert backend.returncode == 0, backend.stderr
    body = backend.stdout.split("define i32 @run()", 1)[1].split("}", 1)[0]
    calls = re.findall(r"call void @(mark|__aevix_epoch_end)\(i32 ([^)]+)\)", body)
    assert [name for name, _ in calls] == ["mark", "__aevix_epoch_end", "mark", "__aevix_epoch_end"]
    assert calls[0][1] == "20"
    assert calls[2][1] == "10"
    assert calls[1][1] != calls[3][1]
