"""Scoped SOS bounds proofs, with both raw IR and runtime as independent gates."""

import hashlib
import os
from pathlib import Path
import re
import subprocess

import pytest


ROOT = Path(__file__).resolve().parents[2]


def compile_and_run(tmp_path, source, sos):
    path = (tmp_path / "bench.aev").resolve()
    path.write_text(source)
    scratch = tmp_path / "build"
    scratch.mkdir()
    env = dict(os.environ, TMPDIR=str(scratch))
    env.pop("AEVIX_SOS", None)
    cli = [ROOT / "aevix", "build", path]
    if sos:
        cli.append("--sos")
    result = subprocess.run(cli, capture_output=True, env=env, text=True, timeout=90)
    assert result.returncode == 0, (result.stdout, result.stderr)
    key = hashlib.sha1(os.fsencode(path)).hexdigest()[:12]
    artifacts = scratch / "aevix-build" / key
    raw = (artifacts / "output.ll").read_text()
    optimized = (artifacts / "output.opt.ll").read_text()
    exe = artifacts / ("program.exe" if os.name == "nt" else "program")
    runtime = subprocess.run([exe], capture_output=True, text=True, timeout=10)
    return raw, optimized, (runtime.returncode, runtime.stdout, runtime.stderr)


def calls_in_function(ir, name):
    func = re.search(r"^define[^\n]*@" + name + r"\([^\n]*\{\n(.*?)^}", ir, re.S | re.M)
    assert func, (name, ir)
    return len(re.findall(r"\bcall\b[^\n]*@__aevix_oob\(", func.group(1)))


def test_hot_counted_loop_proof_elides_raw_bounds_checks_only_with_sos(tmp_path):
    source = """
    func checksum(seed: int): int {
        let scratch: int[8] = [0, 0, 0, 0, 0, 0, 0, 0];
        let result = 0;
        hot {
            for (let i: int = 0; i < 8; i += 1) {
                scratch[i] = (seed + i * 3) % 97;
            }
            for (let i: int = 0; i < 8; i += 1) {
                result += scratch[i] * (i + 1);
            }
        }
        return result;
    }
    for seed in 0..<97 { print checksum(seed); }
    """
    variants = []
    for sos in (False, True):
        scratch = tmp_path / ("enabled" if sos else "disabled")
        scratch.mkdir()
        raw, optimized, observed = compile_and_run(scratch, source, sos)
        assert calls_in_function(raw, "checksum") == (0 if sos else 2)
        # O2 can independently discharge the proof in either mode.
        assert calls_in_function(optimized, "checksum") <= 2
        variants.append(observed)
    expected = "".join(f"{sum((seed + i * 3) % 97 * (i + 1) for i in range(8))}\n" for seed in range(97))
    assert variants == [(0, expected, ""), (0, expected, "")]


@pytest.mark.parametrize(
    ("declarations", "loop", "expected_output"),
    [
        ("let a: int[4] = [1, 2, 3, 4];", "for (let i: int = 0; i < 5; i += 1) { s += a[i]; }",
         "array index 4 out of bounds (size 4)\n"),
        ("let a: int[4] = [1, 2, 3, 4];", "for (let i: int = 0; i < 4; i += 1) { s += a[i+1]; }",
         "array index 4 out of bounds (size 4)\n"),
        ("let a: int[4] = [1, 2, 3, 4];", "for (let i: int = -1; i < 4; i += 1) { s += a[i]; }",
         "array index -1 out of bounds (size 4)\n"),
        ("let a: int[4] = [1, 2, 3, 4];", "for (let i: int = 0; i < 4; i += 1) { i = 4; s += a[i]; }",
         "array index 4 out of bounds (size 4)\n"),
        ("let a: int[4] = [1, 2, 3, 4];", "for (let i: int = 0; i < 4; i += 1) { mutate(i); s += a[i]; }",
         "array index 4 out of bounds (size 4)\n"),
        ("let a: int[4] = [1, 2, 3, 4];", "for i in 0..<4 { i = 4; s += a[i]; }",
         "array index 4 out of bounds (size 4)\n"),
        ("let a = new int[2];", "for (let i: int = 0; i < 4; i += 1) { s += a[i]; }",
         "array index 2 out of bounds (size 2)\n"),
        ("let a: int[4] = [1, 2, 3, 4];", "for (let i: int = 0; i < 4; i += 1) { let i: int = 4; s += a[i]; }",
         "array index 4 out of bounds (size 4)\n"),
    ],
)
def test_hot_bounds_unsupported_forms_keep_guard(tmp_path, declarations, loop, expected_output):
    source = f"""
    func mutate(x: ref int) {{ x = 4; }}
    func probe(): int {{
        {declarations}
        let s = 0;
        hot {{ {loop} }}
        return s;
    }}
    print probe();
    """
    for sos in (False, True):
        scratch = tmp_path / ("enabled" if sos else "disabled")
        scratch.mkdir()
        raw, _, observed = compile_and_run(scratch, source, sos)
        assert calls_in_function(raw, "probe") == 1
        assert observed == (1, expected_output, "")


def test_hot_proof_expires_after_body_and_does_not_apply_to_cold_loop(tmp_path):
    source = """
    func probe(idx: int): int {
        let a: int[4] = [1, 2, 3, 4];
        let s = 0;
        hot {
            for (let i: int = 0; i < 4; i += 1) { s += a[i]; }
            s += a[idx];
        }
        return s;
    }
    func cold(): int {
        let a: int[4] = [1, 2, 3, 4];
        let s = 0;
        for (let i: int = 0; i < 4; i += 1) { s += a[i]; }
        return s;
    }
    print cold();
    print probe(4);
    """
    raw, _, observed = compile_and_run(tmp_path, source, True)
    assert calls_in_function(raw, "probe") == 1
    assert calls_in_function(raw, "cold") == 1
    assert observed == (1, "10\narray index 4 out of bounds (size 4)\n", "")
