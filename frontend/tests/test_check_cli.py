"""The check command runs frontend and sema with an isolated AST."""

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
