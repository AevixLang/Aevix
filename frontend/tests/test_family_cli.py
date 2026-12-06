"""Exercise the source interface with the real native Aevix pipeline."""

import json
import os
from pathlib import Path
import subprocess

import pytest


ROOT = Path(__file__).resolve().parents[2]
TOOLS = ROOT / "tools"
EXAMPLES = TOOLS / "examples" / "family"
SUFFIX = ".exe" if os.name == "nt" else ""


@pytest.fixture(scope="module")
def family_cli(tmp_path_factory):
    executable = tmp_path_factory.mktemp("family-cli") / ("aevix-family" + SUFFIX)
    subprocess.run(
        ["go", "build", "-o", executable, "./cmd/aevix-family"],
        cwd=TOOLS,
        check=True,
    )
    return executable


def invoke(family_cli, *, interface=None, profile=None, module=None, options=()):
    input_args = (
        []
        if "-recover" in options
        else ["-input", profile or EXAMPLES / "scoring.call"]
    )
    return subprocess.run(
        [
            family_cli,
            "-aevix",
            ROOT / ("aevix" + SUFFIX),
            "-contract",
            interface or EXAMPLES / "scoring.interface",
            "-module",
            module or EXAMPLES / "scoring.aev",
            *input_args,
            *options,
        ],
        capture_output=True,
        text=True,
    )


def test_family_runs_native_module_and_emits_checkable_source(family_cli, tmp_path):
    result = invoke(family_cli)
    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines()[-2:] == ["42", "true"]

    translated = invoke(family_cli, options=("-emit",))
    assert translated.returncode == 0, translated.stderr
    assert translated.stdout.startswith('import "')
    assert "let argument_0: family_native.Score" in translated.stdout
    generated = tmp_path / "generated.aev"
    generated.write_text(translated.stdout, encoding="utf-8")
    direct = subprocess.run(
        [ROOT / ("aevix" + SUFFIX), "run", generated],
        capture_output=True,
        text=True,
    )
    assert direct.returncode == 0, direct.stderr
    assert direct.stdout.splitlines()[-2:] == ["42", "true"]

    recovered = invoke(family_cli, options=("-recover", generated))
    assert recovered.returncode == 0, recovered.stderr
    original = (EXAMPLES / "scoring.call").read_text(encoding="utf-8")
    assert json.loads(recovered.stdout) == json.loads(original)

    generated.write_text(translated.stdout + "print 0;\n", encoding="utf-8")
    edited = invoke(family_cli, options=("-recover", generated))
    assert edited.returncode != 0
    assert "E_NOT_GENERATED" in edited.stderr


def test_family_module_can_use_explicit_ref_in_its_implementation(family_cli, tmp_path):
    module = tmp_path / "scoring.aev"
    module.write_text(
        "struct Score { points: i32, accepted: bool }\n"
        "func add_points(total: ref i32, amount: i32) { total += amount; }\n"
        "func adjust(score: Score, amount: i32): Score {\n"
        "    let total = score.points;\n"
        "    add_points(ref total, amount);\n"
        "    return Score { points: total, accepted: score.accepted };\n"
        "}\n",
        encoding="utf-8",
    )
    result = invoke(family_cli, module=module)
    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines()[-2:] == ["42", "true"]


@pytest.mark.parametrize(
    ("patch", "diagnostic"),
    [
        ({"interface_version": 2}, "E_VERSION"),
        ({"arguments": [{"points": 40, "accepted": 1}, 2]}, "E_TYPE"),
        ({"arguments": [{"unexpected": 40, "accepted": True}, 2]}, "E_TYPE"),
        ({"arguments": [{"points": 2147483648, "accepted": True}, 2]}, "E_TYPE"),
    ],
)
def test_family_rejects_bad_input_without_running_module(
    family_cli, tmp_path, patch, diagnostic
):
    profile = tmp_path / "invalid.call"
    data = json.loads((EXAMPLES / "scoring.call").read_text(encoding="utf-8"))
    profile.write_text(json.dumps({**data, **patch}), encoding="utf-8")
    result = invoke(family_cli, profile=profile, module=tmp_path / "missing.aev")
    assert result.returncode != 0
    assert result.stdout == ""
    assert diagnostic in result.stderr
    assert "invalid.call#/" in result.stderr


@pytest.mark.parametrize(
    "edit",
    [
        ("amount: i32", "amount: ref i32"),
        ("points: i32", "points: i64"),
        (") : Score", ") : bool"),
    ],
)
def test_family_rejects_native_signature_drift(family_cli, tmp_path, edit):
    module = tmp_path / "incompatible.aev"
    original = (EXAMPLES / "scoring.aev").read_text(encoding="utf-8")
    module.write_text(original.replace(*edit), encoding="utf-8")
    result = invoke(family_cli, module=module, options=("-emit",))
    assert result.returncode != 0
    assert result.stdout == ""
    assert "E_NATIVE_CONTRACT" in result.stderr
    assert "incompatible.aev:" in result.stderr


def test_family_formats_call_idempotently_without_native_compiler(family_cli, tmp_path):
    profile = tmp_path / "input.call"
    profile.write_text(
        '{"arguments":[{"points":40,"accepted":true},-0],"interface_version":1}',
        encoding="utf-8",
    )

    def format_input(path):
        return subprocess.run(
            [
                family_cli,
                "-contract",
                EXAMPLES / "scoring.interface",
                "-input",
                path,
                "-format",
                "-aevix",
                tmp_path / "missing-compiler",
            ],
            capture_output=True,
            text=True,
        )

    formatted = format_input(profile)
    assert formatted.returncode == 0, formatted.stderr
    assert formatted.stdout == (
        '{\n  "interface_version": 1,\n  "arguments": [\n'
        '    {\n      "accepted": true,\n      "points": 40\n    },\n'
        "    0\n  ]\n}\n"
    )
    profile.write_text(formatted.stdout, encoding="utf-8")
    again = format_input(profile)
    assert again.returncode == 0, again.stderr
    assert again.stdout == formatted.stdout

    original = invoke(family_cli, profile=profile, options=("-emit",))
    assert original.returncode == 0, original.stderr
    assert "let argument_1: i32 = 0;" in original.stdout

    profile.write_text('{"interface_version":2,"arguments":[]}', encoding="utf-8")
    invalid = format_input(profile)
    assert invalid.returncode != 0
    assert invalid.stdout == ""
    assert "E_VERSION" in invalid.stderr


def test_family_machine_diagnostic_has_json_pointer(family_cli, tmp_path):
    profile = tmp_path / "wrong.call"
    profile.write_text(
        '{"interface_version":1,"arguments":[{"points":40,"accepted":1},2]}',
        encoding="utf-8",
    )
    result = invoke(family_cli, profile=profile, options=("-diagnostics=json",))
    assert result.returncode != 0
    assert result.stdout == ""
    assert json.loads(result.stderr) == {
        "schema_version": 1,
        "code": "E_TYPE",
        "message": "expected a JSON boolean",
        "file": str(profile),
        "pointer": "#/arguments/0/accepted",
    }

    profile.write_text("{", encoding="utf-8")
    result = invoke(family_cli, profile=profile, options=("-diagnostics=json",))
    assert result.returncode != 0
    diagnosis = json.loads(result.stderr)
    assert diagnosis["code"] == "E_JSON"
    assert diagnosis["byte_offset"] == 2


def test_family_machine_diagnostic_has_native_position(family_cli, tmp_path):
    module = tmp_path / "wrong.aev"
    source = (EXAMPLES / "scoring.aev").read_text(encoding="utf-8")
    module.write_text(
        source.replace("amount: i32", "amount: ref i32"), encoding="utf-8"
    )
    result = invoke(family_cli, module=module, options=("-diagnostics=json", "-emit"))
    assert result.returncode != 0
    diagnosis = json.loads(result.stderr)
    assert diagnosis["schema_version"] == 1
    assert diagnosis["code"] == "E_NATIVE_CONTRACT"
    assert diagnosis["file"] == str(module)
    assert (diagnosis["line"], diagnosis["column"]) == (3, 1)


def test_family_machine_diagnostic_contains_child_failure(family_cli, tmp_path):
    module = tmp_path / "wrong.aev"
    source = (EXAMPLES / "scoring.aev").read_text(encoding="utf-8")
    module.write_text(source.replace("score.points", "score.unknown"), encoding="utf-8")
    result = invoke(family_cli, module=module, options=("-diagnostics=json", "-emit"))
    assert result.returncode != 0
    diagnosis = json.loads(result.stderr)
    assert diagnosis["code"] == "E_AEVIX"
    assert "unknown member" in diagnosis["message"].lower()
