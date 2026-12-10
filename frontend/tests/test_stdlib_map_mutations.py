"""Model mixed string-map mutations with a Python insertion-ordered dict."""

import json
import os
from pathlib import Path
import random
import subprocess


ROOT = Path(__file__).resolve().parents[2]


def test_string_map_mutations_match_insertion_ordered_oracle(tmp_path):
    keys = ["", "ёж", "🙂", *[f"key-{i}" for i in range(72)]]
    rng = random.Random(351)
    source = ['import "std:collections" as c;', 'let map = c.map_str_int_new();']
    expected_lines = []
    model = {}

    def quote(value):
        return json.dumps(value, ensure_ascii=False)

    def verify():
        step = len(expected_lines)
        for key in (keys[step % len(keys)], "never-added"):
            found = key in model
            var = f"entry{len(source)}"
            source.append(f"let {var} = c.map_str_int_find_entry(map, {quote(key)});")
            source.append(f"assert({var}.found == {str(found).lower()});")
            source.append(f"assert({var}.value == {model.get(key, 0)});")
        key_var, value_var = f"k{step}", f"v{step}"
        source.extend([
            f"let {key_var} = c.map_str_int_keys(map);",
            f"let {value_var} = c.map_str_int_values(map);",
            f"assert(c.map_str_int_size(map) == {len(model)});",
            f"let i{step} = 0;",
            f"while (i{step} < {len(model)}) {{",
            f"    print {key_var}[i{step}], {value_var}[i{step}];",
            f"    i{step} += 1;",
            "}",
        ])
        expected_lines.extend(f"{k} {v}" for k, v in model.items())
        source.append('print "checkpoint";')
        expected_lines.append("checkpoint")

    def put(key, value):
        source.append(f"c.map_str_int_put(map, {quote(key)}, {value});")
        model[key] = value

    def remove(key):
        source.append(f"c.map_str_int_remove(map, {quote(key)});")
        model.pop(key, None)

    verify()
    for i, key in enumerate(keys):
        put(key, i)
    verify()
    for key in keys[1::3]:
        remove(key)
    verify()
    for i in range(240):
        key = rng.choice(keys)
        if i % 3 == 0:
            remove(key)
        else:
            put(key, rng.randint(-7, 7))
        if i % 29 == 0:
            verify()
    source.append("c.map_str_int_clear(map);")
    model.clear()
    verify()
    for key in reversed(keys[:14]):
        put(key, 0)
    verify()

    (tmp_path / "main.aev").write_text("\n".join(source), encoding="utf-8")
    (tmp_path / "aevix.toml").write_text(
        '[package]\nname = "map_mutations"\nversion = "1.0.0"\n', encoding="utf-8",
    )
    want = ("\n".join(expected_lines) + "\n").encode()
    suffix = ".exe" if os.name == "nt" else ""
    cli = ROOT / f"aevix{suffix}"
    env = dict(os.environ, AEVIX_STDLIB=str(ROOT / "stdlib"), AEVIX_OBJECT_CACHE="0")
    env.pop("AEVIX_SOS", None)
    for mode, flags in (("normal", []), ("sos", ["--sos"])):
        program = tmp_path / f"map_{mode}{suffix}"
        built = subprocess.run(
            [cli, "build", *flags, "-o", program], cwd=tmp_path,
            env=env, capture_output=True, timeout=90,
        )
        assert built.returncode == 0, (mode, built.stdout, built.stderr)
        result = subprocess.run([program], capture_output=True, timeout=10)
        assert (result.returncode, result.stdout, result.stderr) == (0, want, b""), (
            mode, result.returncode, result.stdout[:300], result.stderr,
        )
