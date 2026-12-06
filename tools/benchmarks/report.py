#!/usr/bin/env python3
"""Measure Aevix Report against a fixed-default bounded TSV reference in C."""

import argparse
import hashlib
from itertools import permutations
import json
import os
from pathlib import Path
import platform
import statistics
import subprocess
import tempfile

from runtime import capture_sample, output_prefix

HERE = Path(__file__).resolve().parent
C_FLAGS = ("-O2", "-std=c11", "-Wall", "-Wextra", "-Werror")
MIN_ROWS = 1
MAX_ROWS = 1_000_000


def output(rows, groups):
    return (json.dumps({"rows": rows, "groups": list(groups)}, separators=(",", ":")) + "\n").encode("ascii")


def generate(tsv, count, cardinality):
    """Create deterministic input and compute an independent expected report."""
    groups = {}
    with tsv.open("wb") as handle:
        for i in range(count):
            key = f"group-{i % cardinality:03d}"
            amount = (i * 37 % 200_003) - 100_001
            handle.write(f"{key}\t{amount}\n".encode("ascii"))
            group = groups.setdefault(key, {"category": key, "count": 0, "total_cents": 0})
            group["count"] += 1
            group["total_cents"] += amount
    return output(count, groups.values())


def reference_tests(reference, work):
    tsv = work / "reference.tsv"

    def verify(data, *, expected=b"", status=0, diagnostic=b""):
        tsv.write_bytes(data)
        run = subprocess.run([reference, tsv], capture_output=True, timeout=30)
        if run.returncode != status or run.stdout != expected:
            raise RuntimeError(f"reference contract check failed: {run!r}")
        if diagnostic and diagnostic not in run.stderr:
            raise RuntimeError(f"reference emitted wrong diagnostic: {run.stderr!r}")
        if not diagnostic and run.stderr:
            raise RuntimeError(f"reference emitted unexpected diagnostic: {run.stderr!r}")

    groups = [
        {"category": "food", "count": 2, "total_cents": 100},
        {"category": "books", "count": 1, "total_cents": 50},
    ]
    verify(b"food\t120\r\n\r\nbooks\t50\nfood\t-20", expected=output(3, groups))
    verify(b"", expected=output(0, []))
    verify(b"a-b_0\t-2147483648\n", expected=output(1, [{"category": "a-b_0", "count": 1, "total_cents": -2147483648}]))
    verify(b"key\t2147483647\nkey\t2147483647\n", expected=output(2, [{"category": "key", "count": 2, "total_cents": 4294967294}]))
    max_line = b"key\t" + b"0" * 4091 + b"1"
    verify(max_line + b"\r\n", expected=output(1, [{"category": "key", "count": 1, "total_cents": 1}]))
    verify(max_line + b"0\n", status=2, diagnostic=b"line size limit")
    verify(b"key\t2147483648\n", status=2, diagnostic=b"signed i32")
    verify(b"key\t1\nkey\t+2\n", status=2, diagnostic=b"line 2:")
    verify(b"key\t1\nkey\t2\textra", status=2, diagnostic=b"line 2:")
    verify(b"\x00key\t1\n", status=2, diagnostic=b"ASCII category")
    verify(b"".join(f"g{i}\t1\n".encode("ascii") for i in range(257)), status=2, diagnostic=b"category count limit")
    verify(b"a\t0\n" * (MAX_ROWS + 1), status=2, diagnostic=b"row limit exceeded")


def measure_pair(commands, expected, args, env):
    samples = {name: {"wall_ms": [], "cpu_ms": [], "peak_rss_bytes": []} for name in commands}
    orders = list(permutations(commands))
    for i in range(args.repeats + args.warmups):
        order = orders[i % len(orders)]
        for name in order:
            program, *argv = commands[name]
            (actual, diagnostics), wall, rss, cpu_ms = capture_sample(program, argv, env)
            if diagnostics:
                raise RuntimeError(f"{name} emitted unexpected diagnostics: {diagnostics!r}")
            if actual != expected:
                actual_sha = hashlib.sha256(actual).hexdigest()
                raise RuntimeError(f"{name} output differs from the independent oracle (sample {i + 1}, SHA-256 {actual_sha})")
            if i >= args.warmups:
                samples[name]["wall_ms"].append(round(wall, 4))
                samples[name]["cpu_ms"].append(round(cpu_ms, 4))
                samples[name]["peak_rss_bytes"].append(rss)
    for value in samples.values():
        value["median_wall_ms"] = statistics.median(value["wall_ms"])
        value["median_cpu_ms"] = statistics.median(value["cpu_ms"])
        memory = [rss for rss in value["peak_rss_bytes"] if rss is not None]
        value["median_peak_rss_bytes"] = statistics.median(memory) if memory else None
    return samples


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--report", type=Path, help="prebuilt Aevix Report executable")
    mode.add_argument("--reference-only", action="store_true", help="compile and test the C reference without benchmarking")
    parser.add_argument("--report-sos", type=Path, help="optional executable built from exactly the same Report source with SOS enabled")
    parser.add_argument("--sizes", type=int, nargs="+", default=(1_000, 100_000, 1_000_000))
    parser.add_argument("--groups", type=int, default=64)
    parser.add_argument("--repeats", type=int, default=7)
    parser.add_argument("--warmups", type=int, default=2)
    parser.add_argument("--cc", default="clang")
    parser.add_argument("--revision", help="source revision used to build the supplied report")
    parser.add_argument("--aevix-version", help="compiler version and flags used to build the supplied report")
    args = parser.parse_args()

    if any(not MIN_ROWS <= n <= MAX_ROWS for n in args.sizes):
        parser.error("sizes must be between 1 and 1000000 rows")
    if len(set(args.sizes)) != len(args.sizes):
        parser.error("sizes must be distinct")
    if not 1 <= args.groups <= 256:
        parser.error("groups must be between 1 and 256")
    if args.repeats < 3 or args.warmups < 1:
        parser.error("require at least 3 repeats and 1 warmup")
    if args.report and not hasattr(os, "wait4"):
        parser.error("paired RSS measurements require Unix process accounting")

    if args.report_sos and not args.report:
        parser.error("--report-sos requires --report")
    report = args.report.resolve(strict=True) if args.report else None
    report_sos = args.report_sos.resolve(strict=True) if args.report_sos else None
    env = dict(os.environ)
    env.pop("AEVIX_SOS", None)
    with tempfile.TemporaryDirectory(prefix="aevix-report-bench-") as folder:
        work = Path(folder).resolve()
        reference = work / "report-c"
        subprocess.run([args.cc, *C_FLAGS, HERE / "report.c", "-o", reference], check=True, env=env)
        reference_tests(reference, work)
        if not report:
            print("C report reference: 12 contract tests passed")
            return
        config = work / "default.json"
        config.write_bytes(b"{}\n")
        workloads = []
        invalid = work / "malformed.tsv"
        invalid.write_bytes(b"books\t20\nbooks\tbad\n")
        rejection = {}
        for label, executable in (("normal", report), ("sos", report_sos)):
            if executable:
                run = subprocess.run([executable, config, invalid], capture_output=True, timeout=30, env=env)
                outcome = (run.returncode, run.stdout, run.stderr)
                if run.returncode != 2 or run.stdout or b"line 2:" not in run.stderr:
                    raise RuntimeError(f"{label} accepted malformed input or lost the diagnostic: {outcome!r}")
                rejection[label] = outcome
        if report_sos and rejection["normal"] != rejection["sos"]:
            raise RuntimeError(f"SOS changed the malformed-input diagnostic: {rejection!r}")
        for size in args.sizes:
            tsv = work / f"input-{size}.tsv"
            expected = generate(tsv, size, args.groups)
            commands = {
                "aevix": (report, config, tsv),
                "c": (reference, tsv),
            }
            if report_sos:
                commands["aevix_sos"] = (report_sos, config, tsv)
            workloads.append({
                "rows": size,
                "group_count": min(size, args.groups),
                "input_bytes": tsv.stat().st_size,
                "expected_output_sha256": hashlib.sha256(expected).hexdigest(),
                "results": measure_pair(commands, expected, args, env),
            })
        print(json.dumps({
            "metric": "fresh native processes, startup and I/O included, compilation excluded",
            "scope": "default Aevix config and file input; C uses equivalent constants without parsing JSON",
            "system": platform.system(),
            "architecture": platform.machine(),
            "release": platform.release(),
            "warmups_per_language": args.warmups,
            "repeats_per_language": args.repeats,
            "aevix_report_sha256": hashlib.sha256(report.read_bytes()).hexdigest(),
            "aevix_sos_sha256": hashlib.sha256(report_sos.read_bytes()).hexdigest() if report_sos else None,
            "verified_malformed_input_exit": rejection["normal"][0],
            "aevix_report_revision": args.revision,
            "aevix_compiler": args.aevix_version,
            "c_compiler": output_prefix([args.cc, "--version"], env),
            "c_flags": C_FLAGS,
            "workloads": workloads,
        }, indent=2))


if __name__ == "__main__":
    main()
