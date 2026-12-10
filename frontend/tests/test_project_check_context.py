"""Check an explicit source using its own manifest's native signatures."""

import json
import os
from pathlib import Path
import subprocess


CLI = Path(__file__).resolve().parents[2] / ("aevix.exe" if os.name == "nt" else "aevix")
REPORT = {"schema_version": 1, "column_encoding": "utf-8-bytes", "diagnostics": []}


def check(directory, *args):
    return subprocess.run(
        [CLI, "check", *args], cwd=directory, capture_output=True, timeout=30,
    )


def test_project_context_for_an_explicit_native_source(tmp_path):
    project = tmp_path / "project with spaces"
    source_dir = project / "src"
    source_dir.mkdir(parents=True)
    source = source_dir / "alternate.aev"
    source.write_text("print calc_value(to_i32(42));\n", encoding="utf-8")
    (source_dir / "main.aev").write_text(source.read_text(encoding="utf-8"), encoding="utf-8")
    (project / "aevix.toml").write_text(
        '[build]\nentry = "src/main.aev"\nlink_files = ["absent.o"]\n'
        '[native]\ncalc_value = "i32(i32)"\n', encoding="utf-8",
    )
    elsewhere = tmp_path / "other-project"
    elsewhere.mkdir()
    (elsewhere / "aevix.toml").write_text(
        '[native]\ncalc_value = "i64(i64)"\n', encoding="utf-8",
    )

    entry = check(project, "--format", "json")
    assert entry.returncode == 0 and entry.stderr == b""
    assert json.loads(entry.stdout) == REPORT

    standalone = check(project, source, "--format", "json")
    assert standalone.returncode == 1 and standalone.stderr == b""
    assert json.loads(standalone.stdout)["diagnostics"][0]["code"] == "AEVIX_SEMA"

    contextual = check(elsewhere, "--project", source, "--format", "json")
    assert contextual.returncode == 0 and contextual.stderr == b""
    assert json.loads(contextual.stdout) == REPORT
    contextual_text = check(elsewhere, source, "--project")
    assert (contextual_text.returncode, contextual_text.stdout, contextual_text.stderr) == (0, b"", b"")

    source.write_text("print calc_value();\n", encoding="utf-8")
    wrong = check(elsewhere, source, "--project", "--format", "json")
    assert wrong.returncode == 1 and wrong.stderr == b""
    diagnostic = json.loads(wrong.stdout)["diagnostics"][0]
    assert diagnostic["code"] == "AEVIX_SEMA"
    assert Path(diagnostic["source"]).resolve() == source.resolve()


def test_explicit_project_context_requires_a_manifest(tmp_path):
    source = tmp_path / "standalone.aev"
    source.write_text("print 42;\n", encoding="utf-8")
    baseline = check(tmp_path, source, "--format", "json")
    assert baseline.returncode == 0 and json.loads(baseline.stdout) == REPORT
    contextual = check(tmp_path, source, "--project", "--format", "json")
    assert contextual.returncode == 1 and contextual.stderr == b""
    diagnostic = json.loads(contextual.stdout)["diagnostics"][0]
    assert diagnostic["code"] == "AEVIX_CHECK_INPUT" and "aevix.toml" in diagnostic["message"]
