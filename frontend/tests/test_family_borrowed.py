"""Exercise the Family v2 proof, snapshots, and JSON through public commands."""

import json
import subprocess

import pytest

from test_family_cli import EXAMPLES, ROOT, SUFFIX, family_cli, invoke


@pytest.fixture
def borrowed(tmp_path):
    module = tmp_path / "checksum.aev"
    module.write_bytes((EXAMPLES / "checksum.aev").read_bytes())
    profile = tmp_path / "checksum.call"
    profile.write_bytes((EXAMPLES / "checksum.call").read_bytes())
    return {
        "module": module,
        "profile": profile,
        "interface": EXAMPLES / "checksum.interface",
    }


@pytest.mark.parametrize("data", [[], [0, 255, 1], [i % 256 for i in range(4096)]])
def test_borrowed_byte_profile_roundtrip(family_cli, tmp_path, borrowed, data):
    profile = {"interface_version": 2, "arguments": [data]}
    borrowed["profile"].write_text(json.dumps(profile), encoding="utf-8")
    oracle = str(sum(data))
    native = invoke(family_cli, **borrowed)
    assert native.returncode == 0, native.stderr
    assert native.stdout.splitlines()[-1] == oracle

    formatted = invoke(family_cli, **borrowed, options=("-format",))
    assert formatted.returncode == 0, formatted.stderr
    assert json.loads(formatted.stdout) == profile
    borrowed["profile"].write_text(formatted.stdout, encoding="utf-8")
    assert invoke(family_cli, **borrowed, options=("-format",)).stdout == formatted.stdout

    module = borrowed["module"]
    module.write_bytes(module.read_bytes().replace(b"\n", b"\r\n"))
    emitted = invoke(family_cli, **borrowed, options=("-emit",))
    assert emitted.returncode == 0, emitted.stderr
    assert emitted.stdout.startswith("func family_buffer_checksum")
    assert str(module) not in emitted.stdout
    generated = tmp_path / "emitted.aev"
    generated.write_bytes(emitted.stdout.replace("\n", "\r\n").encode())
    recovered = invoke(family_cli, **borrowed, options=("-recover", generated))
    assert recovered.returncode == 0, recovered.stderr
    assert recovered.stdout == formatted.stdout

    # An emitted bridge is independent of changes at the original path.
    module.write_text("print 99;\n", encoding="utf-8")
    for mode in ([], ["--sos"]):
        direct = subprocess.run(
            [ROOT / ("aevix" + SUFFIX), "run", generated, *mode],
            capture_output=True, text=True, timeout=120,
        )
        assert direct.returncode == 0, direct.stderr
        assert direct.stdout.splitlines()[-1] == oracle


@pytest.mark.parametrize(
    ("version", "data", "code", "pointer"),
    [
        (1, [1], "E_VERSION", "#/interface_version"),
        (2, [256], "E_TYPE", "#/arguments/0/0"),
        (2, [-1], "E_TYPE", "#/arguments/0/0"),
        (2, [1.0], "E_TYPE", "#/arguments/0/0"),
        (2, ["1"], "E_TYPE", "#/arguments/0/0"),
        (2, None, "E_TYPE", "#/arguments/0"),
        (2, [0] * 4097, "E_TYPE", "#/arguments/0"),
    ],
)
def test_borrowed_rejects_bad_profile_without_module(family_cli, borrowed, version, data, code, pointer):
    borrowed["module"].unlink()
    call = {"interface_version": version, "arguments": [data]}
    borrowed["profile"].write_text(json.dumps(call), encoding="utf-8")
    result = invoke(family_cli, **borrowed, options=("-diagnostics=json",))
    assert result.returncode != 0 and result.stdout == ""
    assert json.loads(result.stderr)["code"] == code
    assert json.loads(result.stderr)["pointer"] == pointer


@pytest.mark.parametrize("edit", [
    ("sum += to_i64(data[i])", "data[i] = to_u8(42)"),
    ("let sum: i64 = 0", "let alias: u8[] = data"),
    ("sum += to_i64(data[i])", "sum += helper(data)"),
    ("i += 1", "i += 0"),
    ("return sum;", "return data;"),
    ("while (i < len(data))", "while (i <= len(data))"),
    ("func family_buffer_checksum", "import \"std:math\";\nfunc family_buffer_checksum"),
    ("func family_buffer_checksum", "let saved = 0;\nfunc family_buffer_checksum"),
])
def test_borrowed_proof_rejects_mutation_escape_or_unbounded_loop(family_cli, borrowed, edit):
    module = borrowed["module"]
    module.write_text(module.read_text(encoding="utf-8").replace(*edit), encoding="utf-8")
    result = invoke(family_cli, **borrowed, options=("-diagnostics=json", "-emit"))
    assert result.returncode != 0 and result.stdout == ""
    assert json.loads(result.stderr)["code"] == "E_BORROW"


def test_recover_borrowed_checks_whole_source(family_cli, tmp_path, borrowed):
    emitted = invoke(family_cli, **borrowed, options=("-emit",))
    assert emitted.returncode == 0, emitted.stderr
    generated = tmp_path / "changed.aev"
    for source in (emitted.stdout + "print 8;\n", emitted.stdout.replace("i += 1", "i += 2")):
        generated.write_text(source, encoding="utf-8")
        result = invoke(family_cli, **borrowed, options=("-diagnostics=json", "-recover", generated))
        assert result.returncode != 0 and result.stdout == ""
        assert json.loads(result.stderr)["code"] == "E_NOT_GENERATED"


def test_version_one_still_rejects_mode_even_if_null(family_cli, tmp_path):
    contract = json.loads((EXAMPLES / "scoring.interface").read_text(encoding="utf-8"))
    contract["function"]["parameters"][0]["mode"] = None
    changed = tmp_path / "changed.interface"
    changed.write_text(json.dumps(contract), encoding="utf-8")
    result = invoke(family_cli, interface=changed, options=("-diagnostics=json", "-format"))
    assert result.returncode != 0 and result.stdout == ""
    assert json.loads(result.stderr)["code"] == "E_JSON"
