"""Monotonic clock and bounded blocking waits."""
from pathlib import Path
import os
import subprocess

import pytest

ROOT = Path(__file__).resolve().parents[2]
CLI = Path(os.environ.get("AEVIX_TEST_CLI", ROOT / "aevix"))

SOURCE = """
import "std:time" as time;
let begin = time.monotonic_ns();
let good = time.sleep_ms(2);
let finish = time.monotonic_ns();
let delta = time.elapsed_ns(begin, finish);
print begin >= to_i64(0), finish >= begin, delta >= to_i64(2000000), good;
print time.sleep_ms(0), time.sleep_ms(-1), time.sleep_ms(86400001);
let too_long: i64 = 86400000000001;
print time.sleep_ns(too_long);
print time.elapsed_ns(to_i64(5), to_i64(3)), time.elapsed_ns(to_i64(1), to_i64(3));
"""


@pytest.mark.skipif(os.name == "nt", reason="POSIX monotonic clock")
@pytest.mark.parametrize("sos", [False, True])
def test_time_library_on_native_pipeline(tmp_path, sos):
    (tmp_path / "main.aev").write_text(SOURCE)
    (tmp_path / "aevix.toml").write_text('[build]\nentry = "main.aev"\n')
    output = tmp_path / "probe"
    args = [CLI, "build", "-o", output]
    if sos:
        args.append("--sos")
    built = subprocess.run(args, cwd=tmp_path, capture_output=True, timeout=60)
    assert built.returncode == 0, built.stderr.decode(errors="replace")
    p = subprocess.run([output], capture_output=True, timeout=10)
    assert (p.returncode, p.stdout, p.stderr) == (
        0, b"true true true 0\n0 -1 -1\n-1\n-1 2\n", b"",
    )


def test_time_builtin_types(tmp_path):
    p = tmp_path / "invalid.aev"
    p.write_text("time_monotonic_ns(1);\ntime_sleep_ns();\ntime_sleep_ns(\"no\");\n")
    checked = subprocess.run([CLI, "check", p], capture_output=True, text=True, timeout=15)
    assert checked.returncode != 0
    assert "time_monotonic_ns() expects no arguments" in checked.stderr
    assert "time_sleep_ns() expects one argument" in checked.stderr
    assert "time_sleep_ns() duration must be i64" in checked.stderr


@pytest.mark.skipif(os.name == "nt", reason="POSIX signals")
def test_native_wait_interruption_is_reported(tmp_path):
    # The signal handler is in the host probe, not installed by std:time.
    root = CLI.parent
    runtime = root / "backend/build/runtime.o"
    if not runtime.is_file():
        runtime = root.parent / "libexec/aevix/runtime.o"
    assert runtime.is_file()
    probe = tmp_path / "probe.c"
    probe.write_text('''
#define _POSIX_C_SOURCE 200809L
#include <signal.h>
#include <stdint.h>
#include <sys/time.h>
extern int32_t __aevix_time_sleep_ns(int64_t);
static void wake(int unused) { (void)unused; }
int main(void) {
    struct sigaction action = {0};
    action.sa_handler = wake;
    sigemptyset(&action.sa_mask);
    if (sigaction(SIGALRM, &action, 0) != 0) return 2;
    struct itimerval timer = {0};
    timer.it_value.tv_usec = 20000;
    if (setitimer(ITIMER_REAL, &timer, 0) != 0) return 3;
    return __aevix_time_sleep_ns(1000000000) == -2 ? 0 : 4;
}
''')
    target = tmp_path / "run"
    subprocess.run(["cc", probe, runtime, "-lm", "-o", target], check=True, timeout=20)
    subprocess.run([target], check=True, timeout=5)
