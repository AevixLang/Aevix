"""Fixed-width conversion builtins agree between sema and native codegen."""

from pathlib import Path
import subprocess

import pytest


CLI = Path(__file__).resolve().parents[2] / "aevix"


def program(tmp_path, source, mode):
    path = tmp_path / "convert.aev"
    path.write_text(source, encoding="utf-8")
    (tmp_path / "aevix.toml").write_text(
        '[package]\nname = "convert"\nversion = "0.1.0"\n[build]\nentry = "convert.aev"\n',
        encoding="utf-8",
    )
    executable = tmp_path / "converted"
    build = subprocess.run(
        [CLI, "build", "--mode", mode, "-o", executable], cwd=tmp_path,
        capture_output=True, text=True, timeout=30,
    )
    assert build.returncode == 0, build.stderr
    return subprocess.run([executable], capture_output=True, text=True, timeout=10)


@pytest.mark.parametrize("mode", ["debug", "release"])
def test_all_missing_targets_are_available(tmp_path, mode):
    result = program(tmp_path, """
let base: i64 = 123;
let i8v: i8 = to_i8(base);
let i16v: i16 = to_i16(base);
let i32v: i32 = to_i32(base);
let u16v: u16 = to_u16(base);
let u32v: u32 = to_u32(base);
let u64v: u64 = to_u64(base);
let f32v: f32 = to_f32(base);
let f64v: f64 = to_f64(f32v);
if (i8v == 123 && i16v == 123 && i32v == 123 && u16v == to_u16(123) && u32v == to_u32(123) &&
    u64v == to_u64(123) && f64v == 123.0) { print 42; }
""", mode)
    assert (result.returncode, result.stdout) == (0, "42\n"), result.stderr


@pytest.mark.parametrize("mode", ["debug", "release"])
def test_once_boundaries_and_float_truncation(tmp_path, mode):
    result = program(tmp_path, """
func once(): f64 { print 7; return -128.75; }
let down: i8 = to_i8(once());
let fraction: f64 = -0.75;
let zero: u32 = to_u32(fraction);
let maximum: u64 = 18446744073709551615;
let unchanged: u64 = to_u64(maximum);
if (down == -128 && zero == to_u32(0) && unchanged == maximum) { print 42; }
""", mode)
    assert (result.returncode, result.stdout) == (0, "7\n42\n"), result.stderr


@pytest.mark.parametrize("mode", ["debug", "release"])
@pytest.mark.parametrize(("source_type", "value", "operation"), [
    ("i64", "128", "to_i8"),
    ("i64", "-129", "to_i8"),
    ("i64", "-1", "to_u64"),
    ("u64", "18446744073709551615", "to_i32"),
    ("f64", "65536.0", "to_u16"),
    ("f64", "18446744073709551616.0", "to_u64"),
    ("f64", "1.0 / 0.0", "to_i16"),
    ("f64", "0.0 / 0.0", "to_u32"),
])
def test_dynamic_invalid_result_is_reported(tmp_path, mode, source_type, value, operation):
    result = program(tmp_path, f"let value: {source_type} = {value}; print {operation}(value);", mode)
    assert result.returncode == 1, (result.stdout, result.stderr)
    assert result.stdout == ""
    assert "numeric conversion out of range" in result.stderr


@pytest.mark.parametrize("expression", ["to_i8(128)", 'to_f64("1")', "to_u32()"])
def test_bad_constants_and_types_fail_semantic_check(tmp_path, expression):
    path = tmp_path / "invalid.aev"
    path.write_text(f"print {expression};\n", encoding="utf-8")
    result = subprocess.run([CLI, "check", path], capture_output=True, text=True, timeout=20)
    assert result.returncode != 0, (result.stdout, result.stderr)
