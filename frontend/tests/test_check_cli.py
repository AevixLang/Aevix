"""The check command runs frontend and sema with an isolated AST."""

import json
import os
from pathlib import Path
import shutil
import subprocess

import pytest


ROOT = Path(__file__).resolve().parents[2]
SUFFIX = ".exe" if os.name == "nt" else ""


@pytest.mark.parametrize(
    ("source", "reason"),
    [
        ("print 42;", None),
        ("let value = ;", "parse stage"),
        ("print missing;", "undefined variable"),
    ],
)
def test_check_uses_only_frontend_and_sema(tmp_path, source, reason):
    isolated = tmp_path / "compiler"
    isolated.mkdir()

    cli = isolated / f"aevix{SUFFIX}"
    shutil.copy2(ROOT / cli.name, cli)
    build = isolated / "backend" / "build"
    build.mkdir(parents=True)
    for tool in ("aevix-frontend", "aevix-sema"):
        name = f"{tool}{SUFFIX}"
        shutil.copy2(ROOT / "backend" / "build" / name, build / name)

    program = tmp_path / "program.aev"
    program.write_text(source, encoding="utf-8")
    result = subprocess.run(
        [cli, "check", program.name], cwd=tmp_path, capture_output=True, text=True
    )
    assert result.stdout == ""
    if reason is None:
        assert result.returncode == 0, result.stderr
    else:
        assert result.returncode != 0
        assert reason in result.stderr
        assert program.name in result.stderr

@pytest.mark.parametrize(("nested", "cycle"), [(False, False), (True, False), (True, True)])
def test_bad_import_points_at_actual_import(tmp_path, nested, cycle):
    entry = tmp_path / "entry point.aev"
    dependency = tmp_path / "модуль.aev"
    bad_import = 'import "not-found.aev";'
    if nested:
        entry.write_text('import "модуль.aev";\nprint 1;\n', encoding="utf-8")
        if cycle:
            bad_import = 'import "entry point.aev";'
        dependency.write_text(f"// note\n  {bad_import}\n", encoding="utf-8")
    else:
        entry.write_text(f"// note\n  {bad_import}\n", encoding="utf-8")

    result = subprocess.run(
        [ROOT / f"aevix{SUFFIX}", "check", entry.name, "--format", "json"],
        cwd=tmp_path, capture_output=True, text=True, timeout=30,
    )
    assert result.returncode == 1, (result.stdout, result.stderr)
    report = json.loads(result.stdout)
    assert report["column_encoding"] == "utf-8-bytes"
    assert len(report["diagnostics"]) == 1
    diagnostic = report["diagnostics"][0]
    assert diagnostic["code"] == "AEVIX_IMPORT"
    assert ("circular import" if cycle else "not found") in diagnostic["message"]
    assert Path(diagnostic["source"]).resolve() == (dependency if nested else entry).resolve()
    assert diagnostic["range"]["start"] == {"line": 2, "column": 3}
