"""Array lengths are checked before narrowing to the runtime ABI."""

import os
from pathlib import Path
import subprocess

import pytest


ROOT = Path(__file__).resolve().parents[2]
CLI = ROOT / ("aevix.exe" if os.name == "nt" else "aevix")


@pytest.mark.parametrize(
    ("kind", "value", "error"),
    [
        ("int", "-1", "invalid array length"),
        ("int", "0", "invalid array length"),
        ("u64", "4294967298", "invalid array length"),
        ("int", "1073741824", "allocation too large"),
        ("u16", "2", None),
    ],
)
def test_runtime_array_length(tmp_path, kind, value, error):
    path = tmp_path / "length.aev"
    path.write_text(
        f"func count(n: {kind}): int {{ let values = new int[n]; return len(values); }}\n"
        f"let n: {kind} = {value};\n"
        "print count(n);\n",
        encoding="utf-8",
    )
    result = subprocess.run([CLI, "run", path], capture_output=True, text=True)
    if error is None:
        assert result.returncode == 0, result.stderr
        assert result.stdout.splitlines()[-1] == "2"
    else:
        assert result.returncode == 1
        assert error in result.stderr


def test_constant_allocation_above_limit_rejected_before_execution(tmp_path):
    path = tmp_path / "length.aev"
    path.write_text("let values = new int[1073741824];\n", encoding="utf-8")
    result = subprocess.run([CLI, "build", path], capture_output=True, text=True)
    assert result.returncode == 1
    assert "array size exceeds the allocation limit" in result.stderr
