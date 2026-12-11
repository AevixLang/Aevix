#!/usr/bin/env python3
"""Exercise the native object cache through a real, installed bundle."""

import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--aevix", required=True, type=Path)
    args = parser.parse_args()
    tool = args.aevix.resolve()

    with tempfile.TemporaryDirectory(prefix="aevix-cache-test-") as directory:
        root = Path(directory)
        home = root / "home"
        home.mkdir()
        cache = root / "cache"
        cache.mkdir()
        project = root / "project"
        project.mkdir()
        env = {**os.environ, "HOME": str(home), "XDG_CACHE_HOME": str(cache)}
        env["AEVIX_OBJECT_CACHE"] = "1"
        store = (home / "Library" / "Caches" if sys.platform == "darwin" else cache)
        store = store / "aevix" / "aevix-object-cache-v1"

        def run(*cmd, success=True, overrides=None):
            p = subprocess.run(
                cmd, cwd=project, env={**env, **(overrides or {})},
                text=True, capture_output=True, timeout=120,
            )
            assert (p.returncode == 0) == success, (cmd, p.stdout, p.stderr)
            return p

        def build_run(expected, state):
            p = run(tool, "run", "-v")
            assert p.stdout == expected, p.stdout
            assert f"object cache {state}" in p.stderr, p.stderr
            for stage in ("parse", "sema", "backend", "link"):
                assert any(line.startswith(stage + " ") for line in p.stderr.splitlines()), p.stderr
            has_opt = any(line.startswith("opt ") for line in p.stderr.splitlines())
            has_llc = any(line.startswith("llc ") for line in p.stderr.splitlines())
            assert has_opt == has_llc == (state != "hit"), p.stderr

        source = project / "main.aev"
        source.write_text('import "sample.aev" as s;\nprint s.sample();\n')
        leaf = project / "sample.aev"
        leaf.write_text("func sample(): i32 { return 42; }\n")
        manifest = project / "aevix.toml"
        manifest.write_text(
            '[package]\nname = "cache_sample"\nversion = "1.0.0"\n'
            '[build]\nlink_files = ["native.o"]\n'
        )

        def make_obj(value):
            c = project / "native.c"
            c.write_text(
                '#include <stdio.h>\n'
                '__attribute__((constructor)) static void init(void) {\n'
                f'    puts("native:{value}");\n'
                '}\n'
            )
            run(os.environ.get("CC", "cc"), "-std=c17", "-c", c, "-o", "native.o")

        make_obj(7)
        p = run(tool, "run", "-v", overrides={"AEVIX_OBJECT_CACHE": ""})
        assert p.stdout == "native:7\n42\n"
        assert "object cache bypass" in p.stderr and not list(store.glob("*.obj"))
        build_run("native:7\n42\n", "miss")
        build_run("native:7\n42\n", "hit")
        make_obj(8)
        build_run("native:8\n42\n", "hit")

        previous = leaf.stat()
        leaf.write_text("func sample(): i32 { return 43; }\n")
        os.utime(leaf, ns=(previous.st_atime_ns, previous.st_mtime_ns))
        assert leaf.stat().st_size == previous.st_size
        assert leaf.stat().st_mtime_ns == previous.st_mtime_ns
        build_run("native:8\n43\n", "miss")
        build_run("native:8\n43\n", "hit")
        leaf.write_text("func sample(): i32 { return unknown; }\n")
        failure = run(tool, "run", "-v", success=False)
        assert not failure.stdout
        assert "undefined variable" in failure.stderr
        assert "object cache hit" not in failure.stderr
        leaf.write_text("func sample(): i32 { return 43; }\n")
        build_run("native:8\n43\n", "hit")

        entries = list(store.glob("*.obj"))
        assert len(entries) == 2, entries
        for blob in entries:
            data = blob.read_bytes()
            # Preserve length and header; the content digest must reject it.
            blob.write_bytes(data[:-1] + bytes([data[-1] ^ 1]))
        build_run("native:8\n43\n", "miss")
        build_run("native:8\n43\n", "hit")

        manifest.write_text(manifest.read_text().replace('version = "1.0.0"', 'version = "1.0.1"'))
        build_run("native:8\n43\n", "miss")
        build_run("native:8\n43\n", "hit")
        for expected in ("miss", "hit"):
            p = run(tool, "build", "--mode", "debug", "-o", "debug-program", "-v")
            assert f"object cache {expected}" in p.stderr, p.stderr
        assert run(project / "debug-program").stdout == "native:8\n43\n"

        p = run(tool, "run", "-v", overrides={"AEVIX_OBJECT_CACHE": "0"})
        assert p.stdout == "native:8\n43\n"
        assert "object cache " not in p.stderr
        p = run(tool, "run", "-v", "main.aev")
        assert p.stdout == "43\n"
        assert "object cache " not in p.stderr

        # A substantial default release-profile build must hit without opt-in.
        n = 700
        functions = (
            f"func scale{i}(x: i32): i32 {{ return x * {i + 1} + {i + 3}; }}"
            for i in range(n)
        )
        calls = (f"let v{i}: i32 = scale{i}(7);" for i in range(n))
        source.write_text("\n".join([*functions, *calls, f"print v{n - 1};", ""]))
        for state in ("miss", "hit"):
            p = run(tool, "run", "-v", overrides={"AEVIX_OBJECT_CACHE": ""})
            assert p.stdout == f"native:8\n{8 * n + 2}\n"
            assert f"object cache {state}" in p.stderr, p.stderr
        # Manage only object entries, not package downloads or user files.
        keys = {p.stem for p in store.glob("*.obj")}
        inventory = json.loads(run(tool, "cache", "list", "--json").stdout)
        assert {obj["key"] for obj in inventory} == keys and len(keys) >= 2
        keep = store / "unrelated"
        keep.write_text("unchanged")
        chosen = sorted(keys)[0]
        preview = run(tool, "cache", "clean", "--key", chosen, "--dry-run")
        assert "would remove " + chosen in preview.stdout
        assert {p.stem for p in store.glob("*.obj")} == keys
        run(tool, "cache", "clean", "--key", chosen)
        assert {p.stem for p in store.glob("*.obj")} == keys - {chosen}
        run(tool, "cache", "clean", "--all")
        assert keep.read_text() == "unchanged" and not list(store.glob("*.obj"))
        p = run(tool, "run", "-v")
        assert p.stdout == f"native:8\n{8 * n + 2}\n"
        assert "object cache miss" in p.stderr
    print("Installed object cache passed: verified hits, fresh diagnostics, invalidation and relinking.")


if __name__ == "__main__":
    main()
