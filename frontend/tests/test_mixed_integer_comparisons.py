"""Signed/unsigned comparison is mathematical and never wraps or forms invalid IR."""

from pathlib import Path
import subprocess

import pytest

CLI = Path(__file__).resolve().parents[2] / "aevix"


@pytest.mark.parametrize("mode", ["debug", "release"])
def test_mixed_width_and_sign_order(tmp_path, mode):
    (tmp_path / "aevix.toml").write_text(
        '[package]\nname = "compare"\nversion = "0.1.0"\n[build]\nentry = "main.aev"\n',
        encoding="utf-8",
    )
    (tmp_path / "main.aev").write_text("""
let three: u64 = 3;
let big: u64 = 18446744073709551615;
let zero: u32 = 0;
let byte: u8 = 255;
if (three == 3 && 3 == three && big > 2147483647 && 2147483647 < big &&
    big != 0 && zero == 0 && byte > 254 && 254 < byte &&
    three >= 3 && three <= 3) {
    print 42;
}
""", encoding="utf-8")
    out = tmp_path / "compare"
    built = subprocess.run(
        [CLI, "build", "--mode", mode, "-o", out],
        cwd=tmp_path, capture_output=True, text=True, timeout=30,
    )
    assert built.returncode == 0, built.stderr
    result = subprocess.run([out], capture_output=True, text=True, timeout=10)
    assert (result.returncode, result.stdout) == (0, "42\n"), result.stderr


@pytest.mark.parametrize("source", [
    "let a: i64 = -1; let b: u64 = 0; print a < b;",
    "let a: u8 = 1; print a > 300;",
])
def test_comparison_type_rules_not_relaxed(tmp_path, source):
    path = tmp_path / "rejected.aev"
    path.write_text(source, encoding="utf-8")
    result = subprocess.run([CLI, "check", path], capture_output=True, text=True, timeout=10)
    assert result.returncode != 0
    assert "compatible type" in result.stderr
