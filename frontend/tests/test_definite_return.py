"""Non-void functions must return a value on every reachable exit path."""

from pathlib import Path
import subprocess

import pytest


CLI = Path(__file__).resolve().parents[2] / "aevix"


def invoke(tmp_path, command, source):
    path = tmp_path / "returns.aev"
    path.write_text(source, encoding="utf-8")
    return subprocess.run([CLI, command, path], capture_output=True, text=True, timeout=30)


@pytest.mark.parametrize("source", [
    "func f(): int {}",
    "func f(flag: bool): int { if (flag) { return 1; } }",
    "func f(flag: bool): int { if (flag) { return 1; } else {} }",
    "func f(n: int): int { while (n > 0) { return 1; } }",
    "func f(n: int): int { for i in 0..<n { return i; } }",
    "func f(n: int): int { match (n) { case 0 => { return 1; } } }",
    "func f(flag: bool): int { epoch { if (flag) { return 1; } } }",
])
def test_fallthrough_is_rejected_in_sema(tmp_path, source):
    result = invoke(tmp_path, "check", source)
    assert result.returncode == 1, result.stdout
    assert "may reach the end without returning int" in result.stderr
    assert "returns.aev:1:" in result.stderr


def test_bare_return_needs_a_value(tmp_path):
    result = invoke(tmp_path, "check", "func f(): i64 { return; }")
    assert result.returncode == 1
    assert "return requires a value of type i64" in result.stderr


def test_all_terminal_paths_compile_and_run(tmp_path):
    result = invoke(tmp_path, "run", """
        enum Choice { one, two }
        func seq(flag: bool): int { if (flag) { return 1; } return 2; }
        func branches(flag: bool): int { if (flag) { return 3; } else { return 4; } }
        func literal(): int { if (true) { return 5; } }
        func fallback(n: int): int {
            match (n) { case 0 => { return 6; }, default => { return 7; } }
        }
        func exhaustive(c: Choice): int {
            match (c) { case Choice.one => { return 8; }, case Choice.two => { return 9; } }
        }
        func nested(): int { epoch { return 10; } }
        func hot_return(): int { hot { return 11; } }
        func terminating(flag: bool): int { if (flag) { exit(7); } else { return 12; } }
        func no_result() { return; }
        no_result();
        print seq(false); print branches(true); print literal(); print fallback(1);
        print exhaustive(Choice.two); print nested(); print hot_return(); print terminating(false);
    """)
    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines()[-8:] == ["2", "3", "5", "7", "9", "10", "11", "12"]


def test_exit_branch_still_has_application_status(tmp_path):
    result = invoke(tmp_path, "run", """
        func f(flag: bool): int { if (flag) { exit(7); } else { return 5; } }
        print f(true);
    """)
    assert result.returncode == 7
