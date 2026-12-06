"""SOS scratch storage: evidence in raw/optimized IR plus native parity."""

import hashlib
import os
from pathlib import Path
import re
import subprocess

import pytest


ROOT = Path(__file__).resolve().parents[2]


def build(tmp_path, source, sos):
    root = tmp_path / ("enabled" if sos else "disabled")
    root.mkdir()
    path = (root / "scratch.aev").resolve()
    path.write_text(source)
    env = dict(os.environ, TMPDIR=str(root))
    env.pop("AEVIX_SOS", None)
    flags = ["--sos"] if sos else []
    result = subprocess.run(
        [ROOT / "aevix", "build", path, *flags], capture_output=True, env=env, text=True, timeout=90
    )
    assert result.returncode == 0, (result.stdout, result.stderr)
    key = hashlib.sha1(os.fsencode(path)).hexdigest()[:12]
    artifacts = root / "aevix-build" / key
    raw = (artifacts / "output.ll").read_text()
    optimized = (artifacts / "output.opt.ll").read_text()
    program = artifacts / ("program.exe" if os.name == "nt" else "program")
    runtime = subprocess.run([program], capture_output=True, text=True, timeout=10)
    return raw, optimized, (runtime.returncode, runtime.stdout, runtime.stderr)


def function_ir(ir, symbol):
    body = re.search(r"^define[^\n]*@" + symbol + r"\([^\n]*\{\n(.*?)^}", ir, re.S | re.M)
    assert body, (symbol, ir)
    return body.group(1)


def arena_allocs(ir):
    return len(re.findall(r"\bcall\b[^\n]*@__aevix_alloc\(", ir))


def test_epoch_scratch_reused_and_zeroed_per_activation(tmp_path):
    source = """
    func checksum(n: int): i64 {
        let sum: i64 = 0;
        for batch in 0..<n {
            epoch {
                let scratch: int[] = new int[256];
                let pos = batch % 256;
                sum += scratch[pos];
                scratch[pos] = batch % 97 + 1;
                sum += scratch[pos];
            }
        }
        return sum;
    }
    print checksum(32768);
    """
    expected = sum(batch % 97 + 1 for batch in range(32768))
    for enabled in (False, True):
        raw, optimized, observed = build(tmp_path, source, enabled)
        raw_fn = function_ir(raw, "checksum")
        opt_fn = function_ir(optimized, "checksum")
        assert arena_allocs(raw_fn) == (0 if enabled else 1)
        assert arena_allocs(opt_fn) == (0 if enabled else 1)
        if enabled:
            # One entry slot, not one dynamic stack allocation per iteration.
            entry = raw_fn.split("\nfor.", 1)[0]
            assert re.search(r"sos\.epoch\.scratch.*= alloca \[256 x i32\]", entry)
            assert "@llvm.memset" in raw_fn
        assert observed == (0, f"{expected}\n", "")


def test_epoch_scratch_keeps_defer_on_continue_break_and_return(tmp_path):
    source = """
    let cleaned = 0;
    func cleanup(value: int) { cleaned += value; }
    func probe(stop: int): int {
        let sum = 0;
        for batch in 0..<9 {
            epoch {
                let scratch = new int[1];
                defer cleanup(batch + 1);
                sum += scratch[0];
                scratch[0] = 50;
                if (batch == 0) { continue; }
                if (batch == stop) { return sum + scratch[0]; }
                if (batch == 4) { break; }
            }
        }
        return sum;
    }
    print probe(2), cleaned;
    print probe(6), cleaned;
    """
    for enabled in (False, True):
        raw, _, observed = build(tmp_path, source, enabled)
        assert arena_allocs(function_ir(raw, "probe")) == (0 if enabled else 1)
        assert observed == (0, "50 6\n0 21\n", "")


@pytest.mark.parametrize(
    ("declarations", "body", "output"),
    [
        ("let scratch = new int[4];", "sum += peek(scratch);", "0\n"),
        ("let scratch = new int[4];", "bump(scratch[0]); sum += scratch[0];", "3\n"),
        ("let scratch = new int[4];", "defer remember(scratch[0]); sum += scratch[0];", "0\n"),
        ("let scratch = new int[4];", "let alias = scratch; sum += alias[0];", "0\n"),
        ("let scratch = new int[4];", "scratch = new int[8]; sum += scratch[7];", "0\n"),
        ("let scratch = new int[4];", "if (sum == 0) { let scratch: int[] = [7]; sum += scratch[0]; }", "7\n"),
        ("let width = 4; let scratch = new int[width];", "sum += scratch[0];", "0\n"),
        ("let scratch = new int[257];", "sum += scratch[0];", "0\n"),
    ],
)
def test_epoch_scratch_falls_back_on_unproven_usage(tmp_path, declarations, body, output):
    source = f"""
    func bump(x: ref int) {{ x += 1; }}
    func remember(x: int) {{ }}
    func peek(s: int[]): int {{ return s[0]; }}
    func probe(): int {{
        let sum = 0;
        for step in 0..<3 {{
            epoch {{ {declarations} {body} }}
        }}
        return sum;
    }}
    print probe();
    """
    for enabled in (False, True):
        raw, _, observed = build(tmp_path, source, enabled)
        fn = function_ir(raw, "probe")
        assert arena_allocs(fn) >= 1
        assert "sos.epoch.scratch" not in fn
        assert observed == (0, output, "")


def test_epoch_scratch_respects_cumulative_frame_budget(tmp_path):
    epochs = "\n".join(f"""
        epoch {{
            let scratch = new int[256];
            scratch[0] = {i};
            sum += scratch[0];
        }}
    """ for i in range(1, 6))
    source = f"""
    func budget(): int {{
        let sum = 0;
        for step in 0..<3 {{ {epochs} }}
        return sum;
    }}
    print budget();
    """
    raw, _, observed = build(tmp_path, source, True)
    fn = function_ir(raw, "budget")
    assert len(re.findall(r"sos\.epoch\.scratch\d* = alloca \[256 x i32\]", fn)) == 4
    assert arena_allocs(fn) == 1
    assert observed == (0, "45\n", "")

def test_promoted_epoch_scratch_preserves_runtime_bounds_diagnostic(tmp_path):
    source = """
    func invalid(index: int): int {
        for step in 0..<1 {
            epoch {
                let scratch = new int[2];
                scratch[index] = 3;
            }
        }
        return 0;
    }
    print invalid(2);
    """
    for enabled in (False, True):
        raw, _, observed = build(tmp_path, source, enabled)
        fn = function_ir(raw, "invalid")
        assert arena_allocs(fn) == (0 if enabled else 1)
        assert "@__aevix_oob" in fn
        assert observed == (1, "array index 2 out of bounds (size 2)\n", "")


def test_epoch_scratch_leaves_outer_slice_shadowing_on_arena(tmp_path):
    source = """
    func shadow(): int {
        let scratch = new int[1];
        scratch[0] = 7;
        let sum = scratch[0];
        for step in 0..<3 {
            epoch {
                let scratch = new int[1];
                sum += scratch[0];
                scratch[0] = 5;
                sum += scratch[0];
            }
        }
        return sum;
    }
    print shadow();
    """
    for enabled in (False, True):
        raw, _, observed = build(tmp_path, source, enabled)
        fn = function_ir(raw, "shadow")
        assert arena_allocs(fn) == 2
        assert "sos.epoch.scratch" not in fn
        assert observed == (0, "22\n", "")
