"""Compare checked std:math against Python's exact integer arithmetic."""

import itertools
from pathlib import Path
import random
import subprocess

import pytest

CLI = Path(__file__).resolve().parents[2] / "aevix"
MIN, MAX = -(1 << 63), (1 << 63) - 1


@pytest.mark.parametrize("mode", ["debug", "release"])
def test_checked_arithmetic_matches_oracle(tmp_path, mode):
    rng = random.Random(110)
    samples = [MIN, MIN + 1, -(1 << 32), -((1 << 31) - 1), -2, -1, 0, 1, 2, (1 << 31) - 1, 1 << 32, MAX - 1, MAX]
    pairs = list(itertools.product(samples, repeat=2))
    pairs += [(rng.randint(MIN, MAX), rng.randint(-10, 10)) for _ in range(24)]
    source = ['import "std:math" as math;']
    for i, (lhs, rhs) in enumerate(pairs):
        source += [
            f"let lhs{i}: i64 = {lhs}; let rhs{i}: i64 = {rhs};",
            f"let sum{i} = math.checked_add_i64(lhs{i}, rhs{i});",
            f"let product{i} = math.checked_mul_i64(lhs{i}, rhs{i});",
        ]
        for label, exact in (("sum", lhs + rhs), ("product", lhs * rhs)):
            ok = MIN <= exact <= MAX
            value = exact if ok else 0
            problem = (f"!{label}{i}.ok" if ok else f"{label}{i}.ok")
            source += [f"let expected_{label}{i}: i64 = {value};",
                       f"if ({problem} || {label}{i}.value != expected_{label}{i}) {{ print {i}; exit(2); }}"]
    source.append("print 42;")
    (tmp_path / "main.aev").write_text("\n".join(source), encoding="utf-8")
    (tmp_path / "aevix.toml").write_text(
        '[package]\nname = "checked_math"\nversion = "0.1.0"\n[build]\nentry = "main.aev"\n',
        encoding="utf-8",
    )
    out = tmp_path / "calculation"
    built = subprocess.run(
        [CLI, "build", "--mode", mode, "-o", out],
        cwd=tmp_path, capture_output=True, text=True, timeout=60,
    )
    assert built.returncode == 0, built.stderr
    result = subprocess.run([out], capture_output=True, text=True, timeout=10)
    assert (result.returncode, result.stdout) == (0, "42\n"), (result.stdout, result.stderr)
