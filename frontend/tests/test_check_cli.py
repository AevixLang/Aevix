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


def test_semantic_diagnostics_keep_nested_modules_and_entry_separate(tmp_path):
    entry = tmp_path / "main.aev"
    middle = tmp_path / "bridge.aev"
    leaf = tmp_path / "модуль leaf.aev"
    entry.write_text(
        'import "bridge.aev" as bridge;\nprint unknown_in_main;\n',
        encoding="utf-8",
    )
    middle.write_text(
        'import "модуль leaf.aev" as leaf;\n'
        'func bridged(): i32 {\n'
        '    return leaf.calculate();\n}\n',
        encoding="utf-8",
    )
    leaf.write_text(
        'func calculate(): i32 {\n'
        '    print "é"; print unknown_in_leaf;\n'
        '    return 0;\n}\n',
        encoding="utf-8",
    )

    result = subprocess.run(
        [ROOT / f"aevix{SUFFIX}", "check", entry.name, "--format", "json"],
        cwd=tmp_path, capture_output=True, text=True, timeout=30,
    )
    assert result.returncode == 1, (result.stdout, result.stderr)
    assert not result.stderr
    report = json.loads(result.stdout)
    assert report["schema_version"] == 1
    assert report["column_encoding"] == "utf-8-bytes"
    found = []
    for row in report["diagnostics"]:
        assert row["code"] == "AEVIX_SEMA"
        assert row["message"] == "undefined variable"
        point = row["range"]["start"]
        assert row["range"]["end"] == point
        found.append((Path(row["source"]).resolve(), point["line"], point["column"]))
    assert sorted(found) == sorted([
        (entry.resolve(), 2, 7),
        (leaf.resolve(), 2, len('    print "é"; print '.encode("utf-8")) + 1),
    ])

    result = subprocess.run(
        [ROOT / f"aevix{SUFFIX}", "check", entry.name],
        cwd=tmp_path, capture_output=True, text=True, timeout=30,
    )
    assert result.returncode == 1
    assert f"  --> {leaf.resolve()}:2:" in result.stderr
    assert f"  --> {entry.resolve()}:2:7" in result.stderr


def test_semantic_declaration_pass_uses_import_source(tmp_path):
    entry = tmp_path / "main.aev"
    module = tmp_path / "module.aev"
    entry.write_text('import "module.aev";\nprint 1;', encoding="utf-8")
    module.write_text('\nfunc unsupported(values: ref i32[]): i32 { return 0; }\n', encoding="utf-8")
    result = subprocess.run(
        [ROOT / f"aevix{SUFFIX}", "check", entry.name, "--format", "json"],
        cwd=tmp_path, capture_output=True, text=True, timeout=30,
    )
    assert result.returncode == 1
    report = json.loads(result.stdout)
    diagnostic = report["diagnostics"][0]
    assert diagnostic["message"] == "open array parameters cannot be passed by reference"
    assert diagnostic["source"] == str(module.resolve())
    assert diagnostic["range"]["start"] == {"line": 2, "column": 1}


def test_unattributed_sema_ast_does_not_invent_coordinates(tmp_path):
    entry = tmp_path / "main.aev"
    entry.write_text("print missing;\n", encoding="utf-8")
    tools = ROOT / "backend" / "build"
    out = tmp_path / "program.json"
    frontend = subprocess.run(
        [tools / f"aevix-frontend{SUFFIX}", entry, "-o", out],
        text=True, capture_output=True, timeout=30,
    )
    assert frontend.returncode == 0, (frontend.stdout, frontend.stderr)
    assert set(json.loads(out.read_text())) == {"schemaVersion", "type", "body"}
    sidecar = tmp_path / "program.json.sources.json"
    assert json.loads(sidecar.read_text())["sources"] == [str(entry.resolve())]

    for metadata in ('{"version":1,"sources":["relative.aev"]}', None):
        if metadata is None:
            sidecar.unlink()
        else:
            sidecar.write_text(metadata, encoding="utf-8")
        sema = subprocess.run(
            [tools / f"aevix-sema{SUFFIX}", out, entry, "--json-diagnostics"],
            text=True, capture_output=True, timeout=30,
        )
        assert sema.returncode == 1
        assert json.loads(sema.stderr)["diagnostics"] == [
            {"message": "undefined variable", "severity": "error"},
        ]
