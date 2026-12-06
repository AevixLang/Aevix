#!/usr/bin/env python3
"""Compare SOS semantics and named-function LLVM IR before measuring runtime."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import statistics
import subprocess
import tempfile

from runtime import capture_sample, native_tools

HERE = Path(__file__).resolve().parent
FUNCTIONS = ("sos_checksum", "sos_bounds")


def invoke(executable, args, work, env):
    return subprocess.run([executable, *args], cwd=work, env=env, capture_output=True, timeout=120)


def require_ok(result):
    if result.returncode:
        raise RuntimeError(f"{result.args}: {result.stdout!r} {result.stderr!r}")
    return result.stdout


def build_root(cli, workspace, env):
    doctor = require_ok(invoke(cli, ["doctor"], workspace, env)).decode()
    if "Mode: installed" not in doctor.splitlines():
        return workspace / "tmp" / "aevix-build"
    version = require_ok(invoke(cli, ["--version"], workspace, env)).decode().strip()
    match = re.fullmatch(r"Aevix ([0-9A-Za-z.+-]+)", version)
    if not match or match[1] in (".", ".."):
        raise RuntimeError(f"unrecognized installed build version: {version!r}")
    cache = workspace / "home" / "Library" / "Caches" if platform.system() == "Darwin" else workspace / "cache"
    return cache / "aevix" / "build" / match[1]


def inspect_ir(path):
    data = path.read_bytes()
    ir = data.decode()
    stats = {}
    for symbol in FUNCTIONS:
        match = re.search(r"^define\b[^\n]*@" + symbol + r"\([^\n]*\{\n(.*?)^}", ir, re.S | re.M)
        if not match:
            raise RuntimeError(f"{path.name}: missing LLVM definition of @{symbol}")
        body = match[1]
        stats[symbol] = {
            "bounds_failure_calls": len(re.findall(r"\bcall\b[^\n]*@__aevix_oob\(", body)),
            "stack_allocations": len(re.findall(r"\balloca\b", body)),
            "arena_allocations": len(re.findall(r"\bcall\b[^\n]*@__aevix_alloc\(", body)),
            "loop_metadata_sites": len(re.findall(r"!llvm\.loop\s+!\d+", body)),
        }
    return {"sha256": hashlib.sha256(data).hexdigest(), "functions": stats}


def expected_checksum(count, workload):
    if workload == "scratch":
        cycles, tail = divmod(count, 97)
        return cycles * (97 * 98 // 2) + tail * (tail + 1) // 2
    return sum(((seed + i * 3) % 97) * (i + 1) for seed in range(count) for i in range(8))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--aevix", required=True, type=Path)
    parser.add_argument("--workload", choices=("hot", "scratch"), default="hot")
    parser.add_argument("--iterations", type=int)
    parser.add_argument("--repeats", type=int, default=7)
    parser.add_argument("--artifacts", type=Path, help="new directory for both raw and optimized IR files")
    args = parser.parse_args()
    maximum = 20_000_000 if args.workload == "scratch" else 1_000_000
    if args.iterations is None:
        args.iterations = 10_000_000 if args.workload == "scratch" else 200_000
    if not 1 <= args.iterations <= maximum or args.repeats < 3:
        parser.error(f"require 1..{maximum} iterations and at least 3 repeats")
    aevix = args.aevix.resolve(strict=True)
    expected = f"{expected_checksum(args.iterations, args.workload)}\n".encode()
    report = {}
    with tempfile.TemporaryDirectory(prefix="aevix-sos-ir-") as directory:
        work = Path(directory).resolve()
        source = work / f"sos_{args.workload}.aev"
        shutil.copyfile(HERE / source.name, source)
        for name in ("home", "tmp", "cache"):
            (work / name).mkdir()
        env = dict(os.environ)
        env.pop("AEVIX_SOS", None)
        env.update(HOME=str(work / "home"), TMPDIR=str(work / "tmp"),
                   XDG_CACHE_HOME=str(work / "cache"), AEVIX_OBJECT_CACHE="0")
        root = build_root(aevix, work, env)
        build = root / hashlib.sha1(os.fsencode(source)).hexdigest()[:12]
        tool_versions = native_tools(aevix, env)
        binaries = {}
        evidence = {}
        for mode, flags in (("normal", []), ("sos", ["--sos"])):
            require_ok(invoke(aevix, ["build", source, *flags], work, env))
            binaries[mode] = work / mode
            shutil.copyfile(build / "program", binaries[mode])
            binaries[mode].chmod(0o700)
            evidence[mode] = {}
            report[mode] = {"flags": flags, "ir": {}, "wall_ms": [], "cpu_ms": [], "peak_rss_bytes": []}
            for stage, filename in (("raw", "output.ll"), ("optimized", "output.opt.ll")):
                evidence[mode][stage] = (build / filename).read_bytes()
                report[mode]["ir"][stage] = inspect_ir(build / filename)
            for index in ("-1", "0", "7", "8"):
                run = invoke(binaries[mode], ["bounds", index], work, env)
                actual = (run.returncode, run.stdout, run.stderr)
                if index in ("0", "7"):
                    expected_case = (0, f"{int(index)+1}\n".encode(), b"")
                else:
                    expected_case = (1, f"array index {index} out of bounds (size 8)\n".encode(), b"")
                if actual != expected_case:
                    raise RuntimeError(f"{mode}: wrong bounds semantics for {index}: {actual!r}")
        for sample in range(args.repeats + 2):
            order = ("normal", "sos") if sample % 2 == 0 else ("sos", "normal")
            for mode in order:
                output, elapsed, rss, cpu_ms = capture_sample(binaries[mode], ["checksum", str(args.iterations)], env)
                if output != (expected, b""):
                    raise RuntimeError(f"{mode}: checksum oracle mismatch: {output!r}")
                if sample >= 2:
                    report[mode]["wall_ms"].append(round(elapsed, 4))
                    report[mode]["cpu_ms"].append(round(cpu_ms, 4))
                    report[mode]["peak_rss_bytes"].append(rss)
        for mode in report.values():
            mode["median_wall_ms"] = statistics.median(mode["wall_ms"])
            mode["median_cpu_ms"] = statistics.median(mode["cpu_ms"])
            reported = [value for value in mode["peak_rss_bytes"] if value is not None]
            mode["median_peak_rss_bytes"] = statistics.median(reported) if reported else None
        if args.artifacts:
            args.artifacts.mkdir()
            for mode, files in evidence.items():
                for stage, data in files.items():
                    (args.artifacts / f"{mode}-{stage}.ll").write_bytes(data)
        print(json.dumps({
            "system": platform.system(), "architecture": platform.machine(),
            "aevix_sha256": hashlib.sha256(aevix.read_bytes()).hexdigest(),
            "native_tools": tool_versions, "workload": args.workload, "iterations": args.iterations,
            "verified_checksum": int(expected), "verified_bounds": [-1, 0, 7, 8],
            "results": report,
        }, indent=2))


if __name__ == "__main__":
    main()
