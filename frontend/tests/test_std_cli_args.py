"""Use std:args to parse actual forwarded arguments in a compiled Aevix program."""

from pathlib import Path
import subprocess

import pytest

CLI = Path(__file__).resolve().parents[2] / "aevix"


@pytest.fixture(scope="module")
def demo(tmp_path_factory):
    base = tmp_path_factory.mktemp("std-args")
    (base / "aevix.toml").write_text(
        '[package]\nname = "args_demo"\nversion = "0.1.0"\n[build]\nentry = "main.aev"\n',
        encoding="utf-8",
    )
    (base / "main.aev").write_text("""
import "std:args" as opts;
let names = new string[2];
names[0] = "--output";
names[1] = "--verbose";
let takes = new bool[2];
takes[0] = true;
takes[1] = false;
let parsed = opts.parse_args(names, takes);
if (parsed.code != 0) {
    stderr_line(f"{parsed.code}:{parsed.index}:{parsed.token}");
    exit(2);
}
if (parsed.seen[0]) { print parsed.option_values[0]; }
if (parsed.seen[1]) { print "verbose"; }
let i = 0;
while (i < parsed.positional_count) { print parsed.positionals[i]; i += 1; }
""", encoding="utf-8")
    out = base / "demo"
    built = subprocess.run([CLI, "build", "-o", out], cwd=base,
                           capture_output=True, text=True, timeout=30)
    assert built.returncode == 0, built.stderr
    return out


@pytest.mark.parametrize(("argv", "expected"), [
    ([], ""),
    (["first", "--output", "файл.tsv", "--verbose", "--", "--output", "-"],
     "файл.tsv\nverbose\nfirst\n--output\n-\n"),
    (["--output", "-4", "second"], "-4\nsecond\n"),
    (["--output", ""], "\n"),
])
def test_success(demo, argv, expected):
    got = subprocess.run([demo, *argv], capture_output=True, text=True, timeout=10)
    assert (got.returncode, got.stdout, got.stderr) == (0, expected, "")


@pytest.mark.parametrize(("argv", "expected"), [
    (["--unknown"], "3:0:--unknown\n"),
    (["one", "--verbose", "--verbose"], "4:2:--verbose\n"),
    (["--output"], "5:0:--output\n"),
    (["--output", "--verbose"], "5:0:--output\n"),
    (["--output=x"], "3:0:--output=x\n"),
    (["x"] * 257, "2:256:\n"),
])
def test_errors_are_diagnostic_only(demo, argv, expected):
    got = subprocess.run([demo, *argv], capture_output=True, text=True, timeout=10)
    assert (got.returncode, got.stdout, got.stderr) == (2, "", expected)
