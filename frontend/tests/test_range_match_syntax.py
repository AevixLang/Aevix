"""Exercise the range and match syntax through the native compiler CLI."""

from pathlib import Path
import subprocess

import pytest

ROOT = Path(__file__).resolve().parents[2]


def run_source(tmp_path, source, *flags):
    program = tmp_path / "syntax.aev"
    program.write_text(source, encoding="utf-8")
    return subprocess.run(
        [ROOT / "aevix", "run", program, *flags], capture_output=True, text=True
    )


@pytest.mark.parametrize("flags", [[], ["--sos"]])
def test_range_evaluates_bounds_once_and_keeps_loop_control(tmp_path, flags):
    result = run_source(
        tmp_path,
        """
        let order = 0;
        let upper = 4;
        let i = 12;
        func start() : int { order = order * 10 + 1; return -1; }
        func end() : int { order = order * 10 + 2; return upper; }
        for i in start()..<end() {
            upper = -100;
            if (i == 0) { continue; }
            if (i == 3) { break; }
            print i;
            i = 99;
        }
        print order;
        print i;
        """,
        *flags,
    )
    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines()[-5:] == ["-1", "1", "2", "12", "12"]


def test_range_uses_full_bound_expressions_and_preserves_other_loops(tmp_path):
    result = run_source(
        tmp_path,
        """
        struct End { value: int }
        let end = End { 4 };
        let sum = 0;
        for i in 1 + 1 ..< end.value {
            for j in -1..<1 { sum += i + j; }
        }
        for i in 4..<4 { print "unexpected"; }
        for i in 4..<0 { print "unexpected"; }
        for i in 2147483646..<2147483647 { print i; }
        for n in [1, 2] { sum += n; }
        for (let i = 0; i < 2; i += 1) { sum += i; }
        print sum;
        print 0.5;
        """,
    )
    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines()[-3:] == ["2147483646", "12", "0.500000"]
    assert "unexpected" not in result.stdout


def test_match_statement_accepts_arrows_and_legacy_colons(tmp_path):
    result = run_source(
        tmp_path,
        """
        for i in 0..<3 {
            match (i) {
                case 0 => { print "arrow"; },
                case 1: { print "legacy"; }
                default => { print "fallback"; },
            }
        }
        print match (3) { case 3 => 42, default => 0 };
        """,
    )
    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines()[-4:] == ["arrow", "legacy", "fallback", "42"]


@pytest.mark.parametrize(
    ("source", "message"),
    [
        ("for i in 0..<2 {}\nprint i;", "undefined variable"),
        ("for i in 0..<1.5 {}", "let initialiser type mismatch"),
        ("for i in true..<2 {}", "let initialiser type mismatch"),
        ("for i in 0..<2147483648 {}", "integer literal out of range for int"),
        ('for i in 0..<2 { import "std:math"; }', "only allowed at the top level"),
        ("let n = 0..<2;", "expected ';'"),
        ("match (0) { default: {} default => {} }", "duplicate default branch"),
        (
            "let n = match (0) { default => 1, default => 2 };",
            "duplicate default branch",
        ),
        ("match (0) { case 0 => 42 }", "expected '{'"),
        (
            "enum Color { red }\n"
            "match (Color.red) { case Color.red => {}, case Color.red => {} }",
            "duplicate case 'red'",
        ),
    ],
)
def test_invalid_range_or_match_is_rejected(tmp_path, source, message):
    result = run_source(tmp_path, source)
    assert result.returncode != 0
    assert message in result.stderr
