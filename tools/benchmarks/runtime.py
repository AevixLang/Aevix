#!/usr/bin/env python3
"""Compare Aevix and C runtimes, optionally including Aevix with SOS."""
import argparse
import hashlib
from itertools import permutations
import json
import os
from pathlib import Path
import platform
import shutil
import statistics
import subprocess
import tempfile
import time

HERE = Path(__file__).resolve().parent


def output_prefix(command, env):
    try:
        result = subprocess.run(command, env=env, text=True, capture_output=True, check=True)
    except (OSError, subprocess.SubprocessError):
        return "unknown"
    output = result.stdout.strip().splitlines()
    return output[0] if output else "unknown"


def native_tools(cli, env):
    doctor = subprocess.run([cli, "doctor"], env=env, text=True, capture_output=True, check=True)
    fields = {}
    for line in doctor.stdout.splitlines():
        label, sep, value = line.partition(": ")
        if sep and label in ("opt", "llc", "link driver"):
            fields[label] = value.split(" (SDK: ", 1)[0]
    return {name: output_prefix([fields[name], "--version"], env) for name in ("opt", "llc", "link driver")}


def capture_sample(exe, workload_args, env):
    # wait4 gives per-child RSS and avoids the cumulative resource usage of
    # compiler processes. The capture files are created before starting the timer.
    with tempfile.TemporaryFile() as stdout, tempfile.TemporaryFile() as stderr:
        start = time.perf_counter_ns()
        process = subprocess.Popen([exe, *workload_args], env=env, stdout=stdout, stderr=stderr)
        _, status, usage = os.wait4(process.pid, 0)
        elapsed_ms = (time.perf_counter_ns() - start) / 1e6
        process.returncode = os.waitstatus_to_exitcode(status)
        if process.returncode:
            stderr.seek(0)
            raise RuntimeError(f"{exe.name} exited {process.returncode}: {stderr.read().decode(errors='replace')}")
        stdout.seek(0)
        stderr.seek(0)
        # macOS reports bytes, Linux reports KiB. No unsupported-unit guesses.
        scale = {"Darwin": 1, "Linux": 1024}.get(platform.system())
        rss = usage.ru_maxrss * scale if scale and usage.ru_maxrss > 0 else None
        cpu_ms = (usage.ru_utime + usage.ru_stime) * 1000
        return (stdout.read(), stderr.read()), elapsed_ms, rss, cpu_ms


def capture(exe, workload_args, env):
    return capture_sample(exe, workload_args, env)[:3]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--aevix", type=Path, default=HERE.parents[1] / "aevix")
    parser.add_argument("--cc", default="clang")
    parser.add_argument("--workload", choices=("numeric", "arena"), default="numeric")
    parser.add_argument("--iterations", type=int)
    parser.add_argument("--width", type=int, help="elements per arena batch (default: 4096)")
    parser.add_argument("--repeats", type=int, default=7)
    parser.add_argument("--warmups", type=int, default=2)
    parser.add_argument("--compare-sos", action="store_true", help="also build and run the same Aevix source with SOS")
    args = parser.parse_args()
    if args.repeats < 3 or args.warmups < 1:
        parser.error("require at least 3 repeats and 1 warmup")
    if args.workload == "arena":
        iterations = args.iterations if args.iterations is not None else 3000
        width = args.width if args.width is not None else 4096
        if not (1 <= iterations <= 100_000 and 1 <= width <= 32768 and iterations * width <= 100_000_000):
            parser.error("arena: require 1..100000 batches, width 1..32768, at most 100000000 total elements")
        workload_args = [str(iterations), str(width)]
        memory_model = "Aevix epoch rollback vs C calloc/free, one array per batch"
    else:
        iterations = args.iterations if args.iterations is not None else 20_000_000
        if not 1 <= iterations <= 100_000_000 or args.width is not None:
            parser.error("numeric: require 1..100000000 iterations and no arena width")
        workload_args = [str(iterations)]
        memory_model = "no dynamic allocation in the workload loop"
    if not hasattr(os, "wait4"):
        parser.error("this benchmark requires Unix process accounting (macOS/Linux)")

    aevix = args.aevix.resolve(strict=True)
    env = dict(os.environ)
    env.pop("AEVIX_SOS", None)
    cc_flags = ["-O2", "-std=c11"]
    with tempfile.TemporaryDirectory(prefix="aevix-runtime-bench-") as directory:
        work = Path(directory).resolve()
        source = work / "main.aev"
        shutil.copyfile(HERE / f"{args.workload}.aev", source)
        (work / "aevix.toml").write_text(
            '[package]\nname = "runtime_benchmark"\nversion = "0.1.0"\nentry = "main.aev"\n',
            encoding="utf-8",
        )
        env["TMPDIR"] = str(work)
        executables = {}
        # A fresh workspace and explicit output avoid sharing binaries across
        # variants even when the CLI uses an installed per-user build cache.
        env["AEVIX_OBJECT_CACHE"] = "0"
        builds = {}
        modes = {"aevix": []}
        if args.compare_sos:
            modes["aevix_sos"] = ["--sos"]
        for name, flags in modes.items():
            program = work / name
            start = time.perf_counter_ns()
            build = subprocess.run(
                [aevix, "build", "-o", program, "--mode", "release", *flags],
                cwd=work, env=env, text=True, capture_output=True,
            )
            elapsed_ms = (time.perf_counter_ns() - start) / 1e6
            if build.returncode or not program.is_file():
                raise RuntimeError(f"{name} build failed: {build.stdout}\n{build.stderr}")
            builds[name] = {"flags": flags, "wall_ms_single_build": round(elapsed_ms, 4)}
            executables[name] = program
        c = work / f"{args.workload}-c"
        subprocess.run([args.cc, *cc_flags, HERE / f"{args.workload}.c", "-o", c], env=env, check=True)
        executables["c"] = c
        expected = None
        results = {name: {"wall_ms": [], "cpu_ms": [], "peak_rss_bytes": []} for name in executables}
        orders = list(permutations(executables))
        for i in range(args.warmups + args.repeats):
            # Cycle through orders so no variant is always first or last.
            order = orders[i % len(orders)]
            sample = {}
            for name in order:
                output, elapsed_ms, rss, cpu_ms = capture_sample(executables[name], workload_args, env)
                sample[name] = output
                if i >= args.warmups:
                    results[name]["wall_ms"].append(round(elapsed_ms, 4))
                    results[name]["cpu_ms"].append(round(cpu_ms, 4))
                    results[name]["peak_rss_bytes"].append(rss)
            if any(value != sample["aevix"] for value in sample.values()) or expected not in (None, sample["aevix"]):
                raise RuntimeError(f"output mismatch, sample {i + 1}: {sample!r}")
            expected = sample["aevix"]

        for result in results.values():
            result["median_wall_ms"] = statistics.median(result["wall_ms"])
            result["median_cpu_ms"] = statistics.median(result["cpu_ms"])
            reported = [value for value in result["peak_rss_bytes"] if value is not None]
            result["median_peak_rss_bytes"] = statistics.median(reported) if reported else None
        tool_versions = native_tools(aevix, env)
        print(json.dumps({
            "metric": "fresh native process, wall time including startup/output, excluding build",
            "system": platform.system(),
            "architecture": platform.machine(),
            "workload": args.workload,
            "workload_args": workload_args,
            "memory_model": memory_model,
            "warmups_per_language": args.warmups,
            "repeats_per_language": args.repeats,
            "verified_output": expected[0].decode("ascii").strip(),
            "verified_stderr": expected[1].decode("utf-8", errors="backslashreplace"),
            "aevix_builds": builds,
            "aevix_checkout": output_prefix(["git", "-C", str(aevix.parent), "rev-parse", "HEAD"], env),
            "aevix_binary_sha256": hashlib.sha256(aevix.read_bytes()).hexdigest(),
            "aevix_flags": "--mode release; no PGO; object cache disabled; see aevix_builds for SOS",
            "llvm_opt": tool_versions["opt"],
            "llvm_llc": tool_versions["llc"],
            "aevix_linker": tool_versions["link driver"],
            "c_compiler": output_prefix([args.cc, "--version"], env),
            "c_flags": cc_flags,
            "results": results,
        }, indent=2))


if __name__ == "__main__":
    main()
