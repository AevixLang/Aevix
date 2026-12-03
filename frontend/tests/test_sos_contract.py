"""Regression tests for observable behaviour of compiler optimizations."""

from pathlib import Path
import subprocess

import pytest


ROOT = Path(__file__).resolve().parents[2]


def run_program(tmp_path, source, flags):
    path = tmp_path / "program.aev"
    path.write_text(source)
    return subprocess.run(
        [ROOT / "aevix", "run", path, *flags],
        capture_output=True,
        text=True,
    )


@pytest.mark.parametrize("flags", [[], ["--sos"]])
def test_constant_assert_uses_numeric_comparison(tmp_path, flags):
    result = run_program(tmp_path, "assert(1 != 2.0);\nprint 42;\n", flags)
    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines()[-1] == "42"

    result = run_program(tmp_path, "assert(1 == 2.0);\nprint 42;\n", flags)
    assert result.returncode != 0
    assert "assertion failed at compile time" in result.stderr


@pytest.mark.parametrize("flags", [[], ["--sos"]])
def test_slice_stored_in_global_outlives_callee(tmp_path, flags):
    result = run_program(
        tmp_path,
        """
        let shared = new int[1];
        func rebind() {
            shared = new int[1];
            shared[0] = 77;
        }
        func overwrite() {
            let local = new int[1];
            local[0] = 99;
            print local[0];
        }
        rebind();
        overwrite();
        print shared[0];
        """,
        flags,
    )
    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines()[-2:] == ["99", "77"]


def test_repeated_epoch_allocations_do_not_accumulate_on_stack(tmp_path):
    result = run_program(
        tmp_path,
        """
        let i = 0;
        let total = 0;
        while (i < 16384) {
            epoch {
                let values = new int[256];
                values[0] = i;
                total += values[0];
            }
            i += 1;
        }
        print total;
        """,
        ["--sos"],
    )
    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines()[-1] == "134209536"


def test_dynamic_assert_accepts_wide_integers(tmp_path):
    result = run_program(
        tmp_path,
        'func check(value: u64) { assert(value); }\ncheck(4294967296);\nprint 42;\n',
        [],
    )
    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines()[-1] == "42"

    result = run_program(
        tmp_path,
        'func check(value: u64) { assert(value); }\ncheck(0);\n',
        [],
    )
    assert result.returncode != 0
    assert "assertion failed" in result.stderr.lower()
