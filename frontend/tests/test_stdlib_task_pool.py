"""Checks using the actual Aevix compiler rather than a C worker stand-in."""
from pathlib import Path
import os
import subprocess

import pytest

ROOT = Path(__file__).resolve().parents[2]
CLI = Path(os.environ.get("AEVIX_TEST_CLI", ROOT / "aevix"))

SOURCE = '''
import "std:task" as task;

func score(seed: i64): i64 {
    let v: i64 = seed * to_i64(3);
    return v + to_i64(2);
}
func process(): i64 {
    let p = task.open(2, 2);
    defer task.close_on_exit(p);
    let a = task_submit_i64(p, score, to_i64(7));
    let b = task_submit_i64(p, score, to_i64(9));
    print p > 0, a > p, b > a, task_submit_i64(p, score, to_i64(1));
    let v: i64 = to_i64(-1);
    print task.take_i64(p, b, ref v), v;
    print task.take_i64(p, b, ref v), v;
    let c = task_submit_i64(p, score, to_i64(5));
    print c > b;
    task.take_i64(p, a, ref v);
    return v;
}
print process();
let p = task.open(1, 2);
print p > 0, task.close(p), task.close(p);
'''

@pytest.mark.skipif(os.name == "nt", reason="POSIX native executor")
@pytest.mark.parametrize("sos", [False, True])
def test_pool_compiled_workers(tmp_path, sos):
    (tmp_path / "main.aev").write_text(SOURCE)
    (tmp_path / "aevix.toml").write_text('[build]\nentry = "main.aev"\n')
    exe = tmp_path / "run"
    p = subprocess.run([CLI, "build", "-o", exe, *(["--sos"] if sos else [])],
                       cwd=tmp_path, capture_output=True, timeout=60)
    assert p.returncode == 0, p.stderr.decode(errors="replace")
    for _ in range(10):
        p = subprocess.run([exe], capture_output=True, timeout=10)
        assert (p.returncode, p.stdout, p.stderr) == (
            0, b"true true true 0\n0 29\n-2 29\ntrue\n23\ntrue true false\n", b"")

@pytest.mark.parametrize("statement, diagnostic", [
    ("task_submit_i64(1, evil, to_i64(1));", "eligible local scalar"),
    ("task_submit_i64(ref slot, safe, to_i64(2));", "explicit ref positions"),
    ("task_take_i64(1, 1, ref slot);", "scalar task signature"),
    ("task_take_i64(1, 1, value);", "explicit ref positions"),
    ("task_pool_open(to_i64(2), 4);", "scalar task signature"),
])
def test_pool_rejects_bad_boundaries(tmp_path, statement, diagnostic):
    source = tmp_path / "negative.aev"
    source.write_text(f'''
func evil(x: i64): i64 {{ print x; return x; }}
func safe(x: i64): i64 {{ return x; }}
let slot: int = 0;
let value: i64 = to_i64(0);
{statement}
''')
    p = subprocess.run([CLI, "check", source], capture_output=True, text=True, timeout=25)
    assert p.returncode != 0 and diagnostic in p.stderr, p


@pytest.mark.skipif(os.name == "nt", reason="POSIX native executor")
def test_pool_native_state_machine(tmp_path):
    """Cover deterministic overlap, queue cancellation, stale IDs and startup failure."""
    source = ROOT / "frontend" / "tests" / "fixtures" / "task_pool_contract.c"
    exe = tmp_path / "pool-state-machine"
    subprocess.run(
        ["cc", "-std=c17", "-O2", "-Wall", "-Wextra", "-Werror", "-pthread",
         "-I", ROOT / "backend" / "src", source, "-o", exe],
        timeout=30, check=True,
    )
    subprocess.run([exe], timeout=15, check=True)
