"""Bounded two-worker scalar ABI and compiler policy."""
from pathlib import Path
import os
import subprocess

import pytest

ROOT = Path(__file__).resolve().parents[2]
CLI = Path(os.environ.get("AEVIX_TEST_CLI", ROOT / "aevix"))

SOURCE = '''
func work(seed: i64): i64 {
    let v: i64 = seed * to_i64(3);
    if (v > to_i64(4)) { v += to_i64(2); }
    return v % to_i64(23);
}
let value: i64 = to_i64(7);
let other: i64 = to_i64(9);
let a: i64 = to_i64(-1);
let b: i64 = to_i64(-1);
print task_pair_i64(work, value, other, ref a, ref b);
print a, b;
print task_pair_i64(work, value, other, ref a, ref a);
print a, b;
'''


@pytest.mark.skipif(os.name == "nt", reason="POSIX native executor")
@pytest.mark.parametrize("sos", [False, True])
def test_pair_and_alias_check(tmp_path, sos):
    (tmp_path / "main.aev").write_text(SOURCE)
    (tmp_path / "aevix.toml").write_text('[build]\nentry = "main.aev"\n')
    exe = tmp_path / "run"
    args = [CLI, "build", "-o", exe]
    if sos:
        args.append("--sos")
    built = subprocess.run(args, cwd=tmp_path, capture_output=True, timeout=60)
    assert built.returncode == 0, built.stderr.decode(errors="replace")
    for _ in range(8):
        result = subprocess.run([exe], capture_output=True, timeout=6)
        assert (result.returncode, result.stdout, result.stderr) == (0, b"0\n0 6\n2\n0 6\n", b"")


@pytest.mark.parametrize("body", [
    "print seed; return seed;",
    "shared = seed; return shared;",
    "return shared;",
    "let data = new int[1]; return seed;",
    "return to_i64(42) / seed;",
    "let narrow: i32 = to_i32(seed); return to_i64(narrow);",
    "while (seed > to_i64(0)) { } return seed;",
    "return helper(seed);",
    "return task_pair_i64(helper, seed, seed, ref shared, ref shared);",
])
def test_pair_rejects_nonlocal_or_unproved_worker(tmp_path, body):
    source = tmp_path / "unsafe.aev"
    source.write_text(f'''
let shared: i64 = to_i64(0);
func helper(x: i64): i64 {{ return x; }}
func risky(seed: i64): i64 {{ {body} }}
let a: i64 = to_i64(0);
let b: i64 = to_i64(0);
task_pair_i64(risky, a, b, ref a, ref b);
''')
    p = subprocess.run([CLI, "check", source], capture_output=True, text=True, timeout=15)
    assert p.returncode != 0
    assert "eligible local scalar i64(i64) function" in p.stderr


@pytest.mark.skipif(os.name == "nt", reason="POSIX native executor")
def test_partial_worker_start_never_admits_callback(tmp_path):
    source = tmp_path / "failure.c"
    source.write_text(r'''
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <errno.h>
#include <stdatomic.h>

static int fail_at, starts;
static atomic_int ran;
static int intercepted_start(pthread_t* t, const pthread_attr_t* a,
                             void* (*f)(void*), void* arg) {
    if (starts++ == fail_at) return EAGAIN;
    return pthread_create(t, a, f, arg);
}
#define pthread_create intercepted_start
#include "aevix_task_pair.inc"
#undef pthread_create

static int64_t worker(int64_t x) {
    atomic_fetch_add(&ran, 1);
    return x + 1;
}

int main(void) {
    for (int repeat = 0; repeat < 24; ++repeat) {
        for (fail_at = 0; fail_at < 2; ++fail_at) {
            starts = 0;
            atomic_store(&ran, 0);
            int64_t a = -9, b = -9;
            if (__aevix_task_pair_i64(worker, 20, 40, &a, &b) != 1 ||
                atomic_load(&ran) != 0 || a != -9 || b != -9) return 1;
        }
        fail_at = -1;
        starts = 0;
        atomic_store(&ran, 0);
        int64_t a = -9, b = -9;
        if (__aevix_task_pair_i64(worker, 20, 40, &a, &b) != 0 ||
            atomic_load(&ran) != 2 || a != 21 || b != 41) return 2;
    }
    return 0;
}
''')
    exe = tmp_path / "failure"
    subprocess.run(
        ["cc", "-std=c17", "-pthread", "-I", ROOT / "backend/src", source, "-o", exe],
        timeout=30, check=True,
    )
    subprocess.run([exe], timeout=10, check=True)
