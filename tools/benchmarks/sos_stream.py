#!/usr/bin/env python3
"""Track the SOS allocation effect through actual bounded binary-file I/O."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import random
import re
import shutil
import statistics
import tempfile

from runtime import capture_sample, native_tools
from sos_ir import build_root, invoke, require_ok

HERE = Path(__file__).resolve().parent


def generate(path, rows):
    # Independent reference: each record has two channel/value pairs. A
    # channel's weight applies to both values even when the channel repeats.
    random_bytes = random.Random(2026)
    remaining = rows
    total = 0
    with path.open("wb") as target:
        while remaining:
            records = min(8192, remaining)
            block = random_bytes.getrandbits(records * 32).to_bytes(records * 4, 'little')
            target.write(block)
            for channel, value in zip(block[::2], block[1::2]):
                total += ((channel & 7) + 1) * value
            remaining -= records
    return f"{rows} {total}\n".encode()


def arena_sites(path):
    match = re.search(r"^define\b[^\n]*@window_total\([^\n]*\{\n(.*?)^}",
                      path.read_text(), re.M | re.S)
    if not match:
        raise RuntimeError(f"window_total is missing from {path}")
    return len(re.findall(r"\bcall\b[^\n]*@__aevix_alloc\(", match[1]))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--aevix", required=True, type=Path)
    parser.add_argument("--rows", type=int, default=3_000_000)
    parser.add_argument("--repeats", type=int, default=7)
    args = parser.parse_args()
    if not 1 <= args.rows <= 10_000_000 or args.repeats < 3 or not hasattr(os, "wait4"):
        parser.error("require 1..10000000 records, at least 3 repeats and Unix wait4")
    cli = args.aevix.resolve(strict=True)
    with tempfile.TemporaryDirectory(prefix="aevix-sos-stream-") as directory:
        work = Path(directory).resolve()
        source = work / "sos_stream.aev"
        shutil.copyfile(HERE / source.name, source)
        for key in ("home", "tmp", "cache"):
            (work / key).mkdir()
        env = dict(os.environ, HOME=str(work / "home"), TMPDIR=str(work / "tmp"),
                   XDG_CACHE_HOME=str(work / "cache"), AEVIX_OBJECT_CACHE="0")
        env.pop("AEVIX_SOS", None)
        data, corrupt = work / "sensors.bin", work / "truncated.bin"
        expected = generate(data, args.rows)
        corrupt.write_bytes(b"012345678")
        empty = work / "empty.bin"
        empty.touch()
        root = build_root(cli, work, env)
        build = root / hashlib.sha1(os.fsencode(source)).hexdigest()[:12]
        binaries, results = {}, {}
        for mode, flags in (("normal", []), ("sos", ["--sos"])):
            require_ok(invoke(cli, ["build", source, *flags], work, env))
            binaries[mode] = work / mode
            shutil.copy2(build / "program", binaries[mode])
            results[mode] = {
                "arena_calls_raw": arena_sites(build / "output.ll"),
                "arena_calls_optimized": arena_sites(build / "output.opt.ll"),
                "wall_ms": [], "cpu_ms": [], "peak_rss_bytes": [],
            }
            bad = invoke(binaries[mode], [corrupt], work, env)
            if (bad.returncode, bad.stdout, bad.stderr) != (
                    2, b"", b"sensor-window: malformed, unreadable, or oversized input\n"):
                raise RuntimeError(f"{mode} did not reject a partial record: {bad!r}")
            clean = invoke(binaries[mode], [empty], work, env)
            if (clean.returncode, clean.stdout, clean.stderr) != (0, b"0 0\n", b""):
                raise RuntimeError(f"{mode} did not accept a clean end of file: {clean!r}")
            missing = invoke(binaries[mode], [work / "missing.bin"], work, env)
            if (missing.returncode, missing.stdout, missing.stderr) != (
                    2, b"", b"sensor-window: cannot open input\n"):
                raise RuntimeError(f"{mode} did not report a missing file: {missing!r}")
        for sample in range(args.repeats + 2):
            for mode in (("normal", "sos") if sample % 2 == 0 else ("sos", "normal")):
                streams, wall, rss, cpu_ms = capture_sample(binaries[mode], [data], env)
                if streams != (expected, b""):
                    raise RuntimeError(f"{mode} diverged from reference: {streams!r}")
                if sample >= 2:
                    results[mode]["wall_ms"].append(round(wall, 4))
                    results[mode]["cpu_ms"].append(round(cpu_ms, 4))
                    results[mode]["peak_rss_bytes"].append(rss)
        for result in results.values():
            result["median_wall_ms"] = statistics.median(result["wall_ms"])
            result["median_cpu_ms"] = statistics.median(result["cpu_ms"])
            reported = [value for value in result["peak_rss_bytes"] if value is not None]
            result["median_peak_rss_bytes"] = statistics.median(reported) if reported else None
        print(json.dumps({
            "system": platform.system(), "architecture": platform.machine(),
            "aevix_sha256": hashlib.sha256(cli.read_bytes()).hexdigest(),
            "tools": native_tools(cli, env), "records": args.rows, "input_bytes": data.stat().st_size,
            "verified_output": expected.decode().strip(), "verified_truncated_exit": 2,
            "results": results,
        }, indent=2))


if __name__ == "__main__":
    main()
