"""Context specialization is separately checked in raw LLVM IR and at runtime."""

import hashlib
import os
from pathlib import Path
import re
import subprocess

import pytest


ROOT = Path(__file__).resolve().parents[2]


def compile_source(tmp_path, source, sos):
    directory = tmp_path / ("enabled" if sos else "disabled")
    directory.mkdir()
    path = (tmp_path / "context.aev").resolve()
    path.write_text(source)
    env = dict(os.environ, TMPDIR=str(directory))
    env.pop("AEVIX_SOS", None)
    args = [ROOT / "aevix", "build", path, *(["--sos"] if sos else [])]
    result = subprocess.run(args, env=env, text=True, capture_output=True, timeout=90)
    key = hashlib.sha1(os.fsencode(path)).hexdigest()[:12]
    return result, directory / "aevix-build" / key


def successful_build(tmp_path, source, sos):
    result, artifacts = compile_source(tmp_path, source, sos)
    assert result.returncode == 0, (result.stderr, result.stdout)
    return (artifacts / "output.ll").read_text(), (artifacts / "output.opt.ll").read_text(), artifacts


def run_binary(artifacts, *argv):
    exe = artifacts / ("program.exe" if os.name == "nt" else "program")
    run = subprocess.run([exe, *argv], text=True, capture_output=True, timeout=10)
    return run.returncode, run.stdout, run.stderr


def function_body(ir, name):
    match = re.search(r"^define[^\n]*@" + re.escape(name) + r"\([^\n]*\{\n(.*?)^}", ir, re.S | re.M)
    assert match, name
    return match.group(1)


def test_literal_selectors_route_once_to_private_variants(tmp_path):
    source = """
    let calls = 0;
    func next_value(): int { calls += 1; return 5; }
    func select(flag: bool, value: int): int {
        if (flag) { return value * 2; } else { return value + 100; }
    }
    print select(true, next_value());
    print select(true, next_value());
    print select(false, next_value());
    print select(argc() > 0, next_value());
    print calls;
    """
    for sos in (False, True):
        raw, optimized, artifacts = successful_build(tmp_path, source, sos)
        assert run_binary(artifacts) == (0, "10\n10\n105\n105\n4\n", "")
        assert run_binary(artifacts, "dynamic") == (0, "10\n10\n105\n10\n4\n", "")
        assert "br i1" in function_body(raw, "select")
        main = function_body(raw, "main")
        assert "define i32 @select(" in optimized
        if sos:
            assert raw.count("define internal i32 @select.sos.true(") == 1
            assert raw.count("define internal i32 @select.sos.false(") == 1
            assert main.count("call i32 @select.sos.true(") == 2
            assert main.count("call i32 @select.sos.false(") == 1
            assert main.count("call i32 @select(") == 1
            assert "br i1" not in function_body(raw, "select.sos.true")
            assert "br i1" not in function_body(raw, "select.sos.false")
        else:
            assert ".sos.true" not in raw and ".sos.false" not in raw
            assert main.count("call i32 @select(") == 4


def test_dynamic_arithmetic_error_unchanged_in_specialized_arm(tmp_path):
    source = """
    func select(flag: bool, left: int, right: int): int {
        if (flag) { return left / right; } else { return left + right; }
    }
    print select(false, 10, to_int(arg(0)));
    print select(true, 10, to_int(arg(0)));
    """
    variants = []
    for sos in (False, True):
        raw, _, artifacts = successful_build(tmp_path, source, sos)
        assert run_binary(artifacts, "2") == (0, "12\n5\n", "")
        variants.append(run_binary(artifacts, "0"))
        if sos:
            assert "@__aevix_invalid_integer_arithmetic" in function_body(raw, "select.sos.true")
            assert "@__aevix_invalid_integer_arithmetic" not in function_body(raw, "select.sos.false")
    assert variants[0] == variants[1]
    assert variants[0][0] != 0
    assert "division or remainder by zero" in (variants[0][1] + variants[0][2]).lower()


def test_original_unselected_branch_still_gets_type_diagnostics(tmp_path):
    source = """
    func select(flag: bool, n: int): int {
        if (flag) { return n; } else { return "not an integer"; }
    }
    print select(true, 42);
    """
    failures = [compile_source(tmp_path, source, sos)[0] for sos in (False, True)]
    assert all(r.returncode != 0 for r in failures)
    assert failures[0].stderr == failures[1].stderr
    assert "return" in failures[1].stderr.lower()


@pytest.mark.parametrize(
    ("declarations", "invocation", "output"),
    [
        ("let global = 2; func f(flag: bool, n: int): int { if (flag) { return global; } else { return n; } }",
         "print f(true, 42);", "2\n"),
        ("func g(n: int): int { return n + 1; } func f(flag: bool, n: int): int { if (flag) { return g(n); } else { return n; } }",
         "print f(true, 42);", "43\n"),
        ("func f(flag: bool, n: int): int { if (flag) { return f(false, n); } else { return n; } }",
         "print f(true, 42);", "42\n"),
        ("func f(flag: bool, n: ref int): int { if (flag) { n += 1; return n; } else { return n; } }",
         "let x = 42; print f(true, x); print x;", "43\n43\n"),
        ("func f(flag: bool, n: int[1]): int { if (flag) { return n[0]; } else { return 0; } }",
         "print f(true, [42]);", "42\n"),
        ("func f(n: int, flag: bool): int { if (flag) { return n; } else { return n + 1; } }",
         "print f(42, true);", "42\n"),
    ],
)
def test_ineligible_functions_keep_the_ordinary_call(tmp_path, declarations, invocation, output):
    raw, _, artifacts = successful_build(tmp_path, declarations + invocation, True)
    assert "call i32 @f(" in function_body(raw, "main")
    assert "@f.sos." not in raw
    assert run_binary(artifacts) == (0, output, "")


def test_module_and_ast_budgets_fall_back_without_changing_results(tmp_path):
    definitions = "".join(
        f"func f{i}(flag: bool, n: int): int {{ if (flag) {{ return n + {i}; }} else {{ return n; }} }}\n"
        for i in range(10)
    )
    definitions += "func big(flag: bool, n: int): int { if (flag) { " + ("n += 1; " * 85) + "return n; } else { return n; } }\n"
    calls = "print big(true, 0);\n" + "".join(f"print f{i}(true, 0);\n" for i in range(10))
    raw, _, artifacts = successful_build(tmp_path, definitions + calls, True)
    assert len(re.findall(r"^define internal i32 @f\d+\.sos\.true\(", raw, re.M)) == 8
    for i in range(10):
        suffix = ".sos.true" if i < 8 else ""
        assert f"call i32 @f{i}{suffix}(" in function_body(raw, "main")
    assert "@big.sos." not in raw
    assert run_binary(artifacts) == (0, "85\n" + "".join(f"{i}\n" for i in range(10)), "")


def test_integer_loop_arm_with_local_state_matches_independent_reference(tmp_path):
    source = """
    func sample(fast: bool, value: int): int {
        if (fast) {
            return value * 3 + 1;
        } else {
            let accumulator: int = value;
            let i: int = 0;
            while (i < 9) {
                accumulator = (accumulator * 17 + i) % 97;
                i += 1;
            }
            return accumulator;
        }
    }
    let seed = to_int(arg(0));
    print sample(true, seed);
    print sample(false, seed);
    """
    for sos in (False, True):
        raw, optimized, artifacts = successful_build(tmp_path, source, sos)
        if sos:
            assert "while.cond" not in function_body(raw, "sample.sos.true")
            assert "while.cond" in function_body(raw, "sample.sos.false")
        assert "while.cond" in function_body(raw, "sample")
        # No assumption that preserved raw variants also survive LLVM O2.
        assert "define i32 @sample(" in optimized
        for seed in range(1, 21):
            acc = seed
            for i in range(9):
                acc = (acc * 17 + i) % 97
            assert run_binary(artifacts, str(seed)) == (0, f"{seed * 3 + 1}\n{acc}\n", "")
