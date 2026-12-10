"""Cross-check guarded dynamic casts while SOS removes real bounds checks."""

import json
import math
import os
from pathlib import Path
import struct
import subprocess


ROOT = Path(__file__).resolve().parents[2]
SOURCE = """
func checksum(): int {
    let a: int[4] = [1, 2, 3, 4];
    let sum = 0;
    hot {
        for (let i: int = 0; i < 4; i += 1) { sum += a[i]; }
    }
    return sum;
}
func read_once(text: string): f64 {
    print "read";
    return to_float(text);
}
print checksum();
let kind = arg(0);
let input = arg(1);
if (kind == "i32") { print to_i32(read_once(input)); }
if (kind == "u32") { print to_u32(read_once(input)); }
if (kind == "u64") { print to_u64(read_once(input)); }
if (kind == "i16/f32") { print to_i16(to_f32(read_once(input))); }
"""
CASES = {
    "i32": ("2147483647.75", "2147483648", "-2147483648.75", "-2147483649", "-0.0", "nan", "+inf", "-inf"),
    "u32": ("4294967295.75", "4294967296", "-0.75", "-1", "nan", "+inf", "-inf"),
    "u64": ("18446744073709549568", "18446744073709551615", "18446744073709551616", "-0.75", "-1", "nan", "+inf", "-inf"),
    "i16/f32": ("32767.999", "32767.9999", "-32768.75", "-32769", "-0.0", "nan", "+inf", "-inf"),
}
LIMITS = {
    "i32": (-(1 << 31), 1 << 31),
    "u32": (0, 1 << 32),
    "u64": (0, 1 << 64),
    "i16/f32": (-(1 << 15), 1 << 15),
}


def expected(kind, text):
    value = float(text)
    if kind == "i16/f32":
        value = struct.unpack("=f", struct.pack("=f", value))[0]
    prefix = b"10\nread\n"
    if math.isfinite(value):
        integer = int(value)
        low, high = LIMITS[kind]
        if low <= integer < high:
            return 0, prefix + f"{integer}\n".encode(), b""
    return 1, prefix, b"numeric conversion out of range\n"


def test_dynamic_cast_guards_survive_applied_sos(tmp_path):
    suffix = ".exe" if os.name == "nt" else ""
    cli = ROOT / f"aevix{suffix}"
    (tmp_path / "main.aev").write_text(SOURCE, encoding="utf-8")
    (tmp_path / "aevix.toml").write_text(
        '[package]\nname = "guard_matrix"\nversion = "1.0.0"\n',
        encoding="utf-8",
    )
    env = dict(os.environ, LC_ALL="C", AEVIX_OBJECT_CACHE="0")
    env.pop("AEVIX_SOS", None)
    for mode in ("debug", "release", "sos"):
        output = tmp_path / (mode + suffix)
        flags = ["--sos-report"] if mode == "sos" else ["--mode", mode]
        build = subprocess.run(
            [cli, "build", *flags, "-o", output],
            cwd=tmp_path, env=env, capture_output=True, timeout=90,
        )
        assert build.returncode == 0, (mode, build.stdout, build.stderr)
        reports = [
            json.loads(line[len(b"AEVIX_SOS_REPORT "):])
            for line in build.stderr.splitlines() if line.startswith(b"AEVIX_SOS_REPORT ")
        ]
        if mode == "sos":
            assert len(reports) == 1 and reports[0]["schema"] == 1
            assert reports[0]["hot_bounds_elided"] >= 1
        else:
            assert reports == []
        for kind, values in CASES.items():
            for text in values:
                result = subprocess.run(
                    [output, kind, text], cwd=tmp_path,
                    env=env, capture_output=True, timeout=10,
                )
                actual = result.returncode, result.stdout, result.stderr
                assert actual == expected(kind, text), (mode, kind, text, actual)
