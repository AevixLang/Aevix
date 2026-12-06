"""Public SOS report behavior and trustworthy compiler-only counters."""

import hashlib
import json
import os
from pathlib import Path
import subprocess

import pytest

ROOT = Path(__file__).resolve().parents[2]
PREFIX = "AEVIX_SOS_REPORT "
SOURCE = """
func probe(flag: bool, value: int): int {
    if (flag) { return value + 1; }
    else { return value - 1; }
}
func hot_total(): int {
    let values: int[2] = [3, 5];
    let local_total = 0;
    hot {
        for (let i: int = 0; i < 2; i += 1) {
            local_total += values[i];
        }
    }
    for (let k: int = 0; k < 4; k += 1) {
        local_total += k * 0;
    }
    return local_total;
}
let total = hot_total();
for round in 0..<4 {
    epoch {
        let scratch = new int[8];
        total += scratch[round];
        scratch[round] = round;
        total += scratch[round];
    }
}
let choose = total > 2;
print probe(true, total), probe(choose, total);
"""


def invoke(tmp, *args, inherited=()):
    env = dict(os.environ, TMPDIR=str(tmp))
    env.pop("AEVIX_SOS", None)
    env.pop("AEVIX_SOS_REPORT", None)
    env.update(inherited)
    return subprocess.run([ROOT / "aevix", *args], cwd=tmp, env=env,
                          capture_output=True, text=True, timeout=120)


def report(result):
    assert result.returncode == 0, (result.args, result.stdout, result.stderr)
    lines = [line for line in result.stderr.splitlines() if line.startswith(PREFIX)]
    assert len(lines) == 1 and PREFIX not in result.stdout, result
    return json.loads(lines[0][len(PREFIX):])


@pytest.mark.parametrize("project", [False, True])
def test_sos_report_counts_applied_sites_and_leaves_output_intact(tmp_path, project):
    source = tmp_path / "main.aev"
    source.write_text(SOURCE)
    key = hashlib.sha1(os.fsencode(source.resolve())).hexdigest()[:12]
    binary = tmp_path / "aevix-build" / key / "program"
    entry_args = [str(source)]
    if project:
        binary = tmp_path / "report-sample"
        entry_args = ["-o", str(binary)]
        (tmp_path / "aevix.toml").write_text('[package]\nname = "report_sample"\nversion = "0.1.0"\nentry = "main.aev"\n')
    bare = invoke(tmp_path, "build", *entry_args, "--sos", inherited={"AEVIX_SOS_REPORT": "1"})
    assert bare.returncode == 0 and PREFIX not in bare.stderr
    old = subprocess.run([binary], text=True, capture_output=True, timeout=10)
    r = report(invoke(tmp_path, "build", *entry_args, "--sos-report"))
    assert r["schema"] == 1
    assert (r["hot_bounds_elided"], r["epoch_scratch_sites"], r["epoch_scratch_bytes"]) == (1, 1, 32)
    assert (r["context_variants"], r["context_specialized_calls"]) == (1, 1)
    assert r["fallbacks"]["context_dynamic_selector"] == 1
    assert r["loop_hints_injected"] == 1
    assert r["fallbacks"]["loop_hints_unproven"] >= 1
    assert str(tmp_path) not in json.dumps(r)
    new = subprocess.run([binary], text=True, capture_output=True, timeout=10)
    assert (old.returncode, old.stdout, old.stderr) == (new.returncode, new.stdout, new.stderr) == (0, "15 15\n", "")


def test_failed_build_and_check_json_do_not_emit_report(tmp_path):
    source = tmp_path / "bad.aev"
    source.write_text("let x: int = does_not_exist;")
    bad = invoke(tmp_path, "build", source, "--sos-report")
    assert bad.returncode != 0 and PREFIX not in (bad.stdout + bad.stderr)
    check = invoke(tmp_path, "check", "--format", "json", source, inherited={"AEVIX_SOS_REPORT": "1"})
    assert check.returncode != 0 and PREFIX not in (check.stdout + check.stderr)
    assert json.loads(check.stdout)["diagnostics"]


def test_sos_report_rejects_nonoptimized_or_partial_build(tmp_path):
    for args in (["--mode", "debug"], ["--stage", "backend"]):
        result = invoke(tmp_path, "build", "--sos-report", *args)
        assert result.returncode != 0 and "sos" in result.stderr.lower()
        assert PREFIX not in (result.stdout + result.stderr)
