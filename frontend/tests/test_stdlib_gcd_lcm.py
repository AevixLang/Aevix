"""Check integer GCD and LCM corner cases against Python's exact arithmetic."""

import math
import os
from pathlib import Path
import random
import subprocess


ROOT = Path(__file__).resolve().parents[2]


def test_gcd_lcm_sign_zero_and_boundaries(tmp_path):
    pairs = [
        (0, 0), (0, -2147483648), (0, -8), (-8, 0),
        (6, 8), (-6, 8), (6, -8), (-6, -8),
        (-2147483648, 6), (6, -2147483648),
        (2147483647, -1), (-2147483647, 1),
    ]
    rng = random.Random(72)
    pairs.extend((rng.randint(-30000, 30000), rng.randint(-30000, 30000)) for _ in range(48))
    source = ['import "std:math" as math;', 'if (arg(0) == "valid") {']
    expected = []
    for a, b in pairs:
        divisor = math.gcd(a, b)
        multiple = math.lcm(a, b)
        terms = [
            (f"math.{function}({a}, {b})", value)
            for function, value in (("gcd", divisor), ("lcm", multiple))
            if value <= 2147483647
        ]
        assert terms
        source.append("print " + ", ".join(term for term, _ in terms) + ";")
        expected.append(" ".join(str(value) for _, value in terms))
    source += [
        '}',
        'if (arg(0) == "gcd-overflow") { print math.gcd(-2147483648, 0); }',
        'if (arg(0) == "lcm-overflow") { print math.lcm(65536, 65537); }',
        'if (arg(0) == "lcm-min") { print math.lcm(-2147483648, 1); }',
    ]
    (tmp_path / "main.aev").write_text("\n".join(source), encoding="utf-8")
    (tmp_path / "aevix.toml").write_text(
        '[package]\nname = "math_edges"\nversion = "1.0.0"\n', encoding="utf-8",
    )
    want = ("\n".join(expected) + "\n").encode()
    suffix = ".exe" if os.name == "nt" else ""
    cli = ROOT / f"aevix{suffix}"
    env = dict(os.environ, AEVIX_STDLIB=str(ROOT / "stdlib"), AEVIX_OBJECT_CACHE="0")
    env.pop("AEVIX_SOS", None)
    for name, flags in (("normal", []), ("sos", ["--sos"])):
        program = tmp_path / f"math_{name}{suffix}"
        built = subprocess.run(
            [cli, "build", *flags, "-o", program], cwd=tmp_path,
            env=env, capture_output=True, timeout=90,
        )
        assert built.returncode == 0, (name, built.stdout, built.stderr)
        for case in ("valid", "gcd-overflow", "lcm-overflow", "lcm-min"):
            result = subprocess.run(
                [program, case], capture_output=True, timeout=10,
            )
            expected_result = (
                (0, want, b"") if case == "valid" else
                (1, b"", b"numeric conversion out of range\n")
            )
            assert (result.returncode, result.stdout, result.stderr) == expected_result, (
                name, case, result,
            )
