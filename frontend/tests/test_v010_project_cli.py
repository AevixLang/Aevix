"""End-to-end contract for the manifest CLI and JSON diagnostics."""

import json
import os
from pathlib import Path
import subprocess

import pytest


ROOT = Path(__file__).resolve().parents[2]
SUFFIX = ".exe" if os.name == "nt" else ""
CLI = ROOT / f"aevix{SUFFIX}"


def cli(where, *args):
    return subprocess.run(
        [CLI, *args], cwd=where, capture_output=True, text=True, encoding="utf-8",
        timeout=30,
    )


def test_scaffold_build_and_run_from_nested_directory(tmp_path):
    result = cli(tmp_path, "new", "demo_app")
    assert result.returncode == 0, result.stderr
    project = tmp_path / "demo_app"
    src = project / "src"
    assert (project / ".gitignore").exists()
    assert cli(src, "check").returncode == 0
    assert cli(src, "test").returncode == 0
    assert cli(src, "run").stdout == "Hello from Aevix!\n"
    for mode in ("release", "debug"):
        built = cli(src, "build", "--mode", mode)
        assert built.returncode == 0, built.stderr
        artifact = Path(built.stdout.strip())
        assert artifact.resolve() == (project / ".aevix" / mode / f"program{SUFFIX}").resolve()
        output = subprocess.check_output([artifact], text=True)
        assert output == "Hello from Aevix!\n"
    duplicate = cli(tmp_path, "new", "demo_app")
    assert duplicate.returncode != 0
    assert (src / "main.aev").read_text() == 'print "Hello from Aevix!";\n'


@pytest.mark.parametrize(
    ("source", "code", "column"), [
        ('print "é"; print missing;', "AEVIX_SEMA", 19),
        ('let value = ;', "AEVIX_PARSE", 13),
    ],
)
def test_machine_diagnostics_byte_columns(tmp_path, source, code, column):
    entry = tmp_path / "данные.aev"
    entry.write_text(source, encoding="utf-8")
    result = cli(tmp_path, "check", "--format", "json", entry.name)
    assert result.returncode == 1
    assert result.stderr == ""
    payload = json.loads(result.stdout)
    assert payload["schema_version"] == 1
    assert payload["column_encoding"] == "utf-8-bytes"
    d = payload["diagnostics"][0]
    assert d["code"] == code and d["severity"] == "error"
    assert Path(d["source"]).resolve() == entry.resolve()
    assert d["range"] == {
        "start": {"line": 1, "column": column},
        "end": {"line": 1, "column": column},
    }


def test_machine_diagnostic_uses_imported_parse_source(tmp_path):
    entry, module = tmp_path / "main.aev", tmp_path / "broken.aev"
    entry.write_text('import "broken.aev";', encoding="utf-8")
    module.write_text('print "never closed', encoding="utf-8")
    result = cli(tmp_path, "check", str(entry), "--format", "json")
    assert result.returncode == 1 and not result.stderr
    d = json.loads(result.stdout)["diagnostics"][0]
    assert d["code"] == "AEVIX_PARSE"
    assert Path(d["source"]).resolve() == module.resolve()
