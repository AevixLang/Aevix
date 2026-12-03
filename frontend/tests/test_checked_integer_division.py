"""Integer division/remainder trap after integer coercions, never via LLVM UB."""

from pathlib import Path
import subprocess

import pytest


CLI = Path(__file__).resolve().parents[2] / "aevix"


def run(tmp_path, source):
    path = tmp_path / "arith.aev"
    path.write_text(source, encoding="utf-8")
    return subprocess.run([CLI, "run", path], capture_output=True, text=True, timeout=30)


@pytest.mark.parametrize("op", ["/", "%", "/="])
@pytest.mark.parametrize(("kind", "lhs", "rhs", "error"), [
    ("i8", "10", "0", "by zero"),
    ("u64", "10", "0", "by zero"),
    ("i8", "-128", "-1", "overflow"),
    ("i16", "-32768", "-1", "overflow"),
    ("i32", "-2147483648", "-1", "overflow"),
    ("i64", "-9223372036854775808", "-1", "overflow"),
])
def test_invalid_operations_exit_one(tmp_path, op, kind, lhs, rhs, error):
    operation = "lhs /= rhs; print lhs;" if op == "/=" else f"print lhs {op} rhs;"
    result = run(
        tmp_path,
        f"func compute(lhs0: {kind}, rhs: {kind}) {{ let lhs: {kind} = lhs0; {operation} }}\n"
        f"let lhs: {kind} = {lhs}; let rhs: {kind} = {rhs}; compute(lhs, rhs);\n",
    )
    assert result.returncode == 1, (result.stdout, result.stderr)
    assert f"integer division or remainder {error}" in result.stderr


def test_constant_invalid_operation_is_not_evaluated_by_llvm(tmp_path):
    result = run(tmp_path, "print 7 / 0;\n")
    assert result.returncode == 1
    assert "integer division or remainder by zero" in result.stderr


def test_valid_operations_and_widening(tmp_path):
    result = run(
        tmp_path,
        "let small: i8 = -128; let wide: i16 = -1; print small / wide;\n"
        "let x: int = -7; let y: int = 3; print x / y; print x % y; x /= y; print x;\n"
        "let u: u8 = 255; let v: u8 = 2; print u / v; print u % v; u /= v; print u;\n",
    )
    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines()[-7:] == ["128", "-2", "-1", "-2", chr(127), chr(1), chr(127)]


def test_float_operations_keep_existing_semantics(tmp_path):
    result = run(
        tmp_path,
        "let numerator: f64 = 7.5; let zero: f64 = 0.0;\n"
        "print numerator / zero; print numerator % zero; numerator /= zero; print numerator;\n",
    )
    assert result.returncode == 0, result.stderr
    assert "integer division" not in result.stderr
    assert [v.lower().lstrip("-") for v in result.stdout.splitlines()[-3:]] == ["inf", "nan", "inf"]


def test_short_circuit_does_not_execute_unreachable_arithmetic(tmp_path):
    result = run(tmp_path, "let x = 0; if (false && (7 / x > 0)) { print 0; } print 42;\n")
    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines()[-1] == "42"
