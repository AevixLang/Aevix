#!/usr/bin/env python3
"""Measure Catalog import and Join with SOS on/off, not compiler runtime."""
from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import statistics
import subprocess
import tempfile
import time

from runtime import capture_sample, native_tools

EXAMPLES = Path(__file__).resolve().parents[2] / "examples"
MODES = {"normal": [], "sos": ["--sos"]}
SENTINEL = b"previous output\n"


def run(exe, args, cwd, env):
    return subprocess.run([exe, *args], cwd=cwd, env=env, capture_output=True, timeout=120)


def checked(result):
    if result.returncode:
        raise RuntimeError(f"{result.args}: {result.stdout!r} {result.stderr!r}")


def fixtures(root, workload, count):
    expected = root / "expected"
    if workload == "catalog":
        source = root / "data"
        source.mkdir()
        (source / "records.tsv").write_bytes(b"".join(
            f"key{i:06d}\tvalue {i}\n".encode() for i in reversed(range(count))
        ))
        expected.write_bytes(b"AEVIX-CATALOG-1\n" + b"".join(
            f"key{i:06d}\tvalue {i}\n".encode() for i in range(count)
        ))
        invalid = root / "invalid"
        invalid.mkdir()
        (invalid / "records.tsv").write_bytes(b"key\tvalue\ninvalid\n")
        return ["import", source], ["import", invalid], expected, b"invalid TSV"
    dimension = root / "lookup.tsv"
    table = {str(i): f"name-{i}" for i in range(503)}
    dimension.write_text("".join(f"{key}\t{value}\n" for key, value in table.items()), encoding="utf-8")
    source = root / "data.tsv"
    with source.open("w", encoding="utf-8", newline="") as src, expected.open("w", encoding="utf-8", newline="") as oracle:
        for i in range(count):
            key = str((i * 43) % 503)
            line = f"{key}\titem-{i}"
            src.write(line + "\n")
            oracle.write(f"{line}\t{table[key]}\n")
    invalid = root / "invalid.tsv"
    invalid.write_bytes(b"0\tvalid\nunknown\tinvalid\n")
    return [dimension, source], [dimension, invalid], expected, b"unknown key"


def equal_bytes(actual, expected):
    # Compare every sample, even if a filesystem reuses its size and timestamp.
    with actual.open("rb") as left, expected.open("rb") as right:
        for chunk in iter(lambda: right.read(65536), b""):
            if left.read(len(chunk)) != chunk:
                return False
        return not left.read(1)


def benchmark(cli, pm, workload, count, repeats, env):
    with tempfile.TemporaryDirectory(prefix=f"aevix-sos-{workload}-") as tmp:
        root = Path(tmp).resolve()
        project = shutil.copytree(EXAMPLES / f"aevix-{workload}", root / workload,
                                  ignore=shutil.ignore_patterns("lib", ".aevix"))
        shutil.copytree(EXAMPLES / "table-format", root / "table-format")
        pins = [project / name for name in ("aevix.toml", "aevix.lock")]
        original_pins = [p.read_bytes() for p in pins]
        checked(run(pm, ["install", "--locked", "--offline"], project, env))
        success, invalid, expected, diagnostic = fixtures(root, workload, count)
        output = root / "result"
        programs, samples, errors = {}, {}, {}
        for mode, flags in MODES.items():
            programs[mode] = root / mode
            start = time.perf_counter_ns()
            checked(run(cli, ["build", "--mode", "release", "-o", programs[mode], *flags], project, env))
            samples[mode] = {"flags": flags, "build_ms": round((time.perf_counter_ns() - start) / 1e6, 4),
                             "wall_ms": [], "cpu_ms": [], "peak_rss_bytes": []}
            output.write_bytes(SENTINEL)
            bad = run(programs[mode], [*invalid, output], root, env)
            errors[mode] = (bad.returncode, bad.stdout, bad.stderr)
            if bad.returncode != 2 or bad.stdout or diagnostic not in bad.stderr or output.read_bytes() != SENTINEL:
                raise RuntimeError(f"{mode}: failure did not preserve the previous output: {errors[mode]!r}")
        if errors["normal"] != errors["sos"]:
            raise RuntimeError(f"SOS changed failure behavior: {errors!r}")
        if [p.read_bytes() for p in pins] != original_pins:
            raise RuntimeError("benchmark build changed the project manifest or lockfile")
        for sample in range(repeats + 2):
            for mode in (MODES if sample % 2 == 0 else reversed(MODES)):
                output.unlink(missing_ok=True)
                streams, wall, rss, cpu_ms = capture_sample(programs[mode], [*success, output], env)
                if streams != (b"", b"") or not output.is_file() or not equal_bytes(output, expected):
                    raise RuntimeError(f"{mode}: run output did not match the independent oracle")
                if sample >= 2:
                    samples[mode]["wall_ms"].append(round(wall, 4))
                    samples[mode]["cpu_ms"].append(round(cpu_ms, 4))
                    samples[mode]["peak_rss_bytes"].append(rss)
        for result in samples.values():
            result["median_wall_ms"] = statistics.median(result["wall_ms"])
            result["median_cpu_ms"] = statistics.median(result["cpu_ms"])
            reported = [rss for rss in result["peak_rss_bytes"] if rss is not None]
            result["median_peak_rss_bytes"] = statistics.median(reported) if reported else None
        return {"rows": count, "verified_failure_exit_code": 2, "verified_output_bytes": expected.stat().st_size,
                "results": samples}


def main():
    parser = argparse.ArgumentParser(description=__doc__, epilog=(
        "Both modes use one input and a byte-for-byte oracle on each run. "
        "Timings describe only the tested workload and machine; do not infer general speedup."))
    parser.add_argument("--aevix", type=Path, required=True)
    parser.add_argument("--aevix-pm", type=Path, required=True)
    parser.add_argument("--catalog-rows", type=int, default=8192)
    parser.add_argument("--join-rows", type=int, default=1_000_000)
    parser.add_argument("--repeats", type=int, default=7)
    args = parser.parse_args()
    if not hasattr(os, "wait4") or not 1 <= args.catalog_rows <= 8192 or not 1 <= args.join_rows <= 1_000_000 or args.repeats < 3:
        parser.error("require Unix wait4, 1..8192 Catalog rows, 1..1000000 Join rows, at least 3 repeats")
    cli, pm = args.aevix.resolve(strict=True), args.aevix_pm.resolve(strict=True)
    env = dict(os.environ, AEVIX_OBJECT_CACHE="0")
    env.pop("AEVIX_SOS", None)
    print(json.dumps({
        "system": platform.system(), "architecture": platform.machine(), "native_tools": native_tools(cli, env),
        "aevix_sha256": hashlib.sha256(cli.read_bytes()).hexdigest(),
        "metric": "fresh native process per run, including input and output I/O, excluding build and oracle",
        "build_metric": "one independent release-mode build per variant, object cache disabled",
        "repeats": args.repeats, "warmups": 2,
        "workloads": {
            "catalog_import": benchmark(cli, pm, "catalog", args.catalog_rows, args.repeats, env),
            "join": benchmark(cli, pm, "join", args.join_rows, args.repeats, env),
        },
    }, indent=2))


if __name__ == "__main__":
    main()
