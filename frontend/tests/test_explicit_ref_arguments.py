"""Call-site ref is optional and its syntax survives the native AST boundary."""

import json
import os
from pathlib import Path
import subprocess

import pytest

from test_arrays import run_and_capture
from test_parser import parse_dict, parse_source
from test_sema import sema_accepted, sema_rejected


ROOT = Path(__file__).resolve().parents[2]
BIN = ROOT / "backend" / "build"
SUFFIX = ".exe" if os.name == "nt" else ""


def command(*args):
    return subprocess.run(args, text=True, capture_output=True, timeout=60)


def test_native_ast_keeps_marker_indices_and_omits_them_for_legacy_calls():
    ast = parse_dict("mix(a, ref b, c, ref d); mix(a, b, c, d);")
    explicit, legacy = ast["body"]
    assert ast["schemaVersion"] == 8
    assert explicit["type"] == legacy["type"] == "Call"
    assert explicit["explicit_ref_args"] == [1, 3]
    assert "explicit_ref_args" not in legacy
    assert [a["value"] for a in explicit["args"]] == [
        a["value"] for a in legacy["args"]
    ] == ["a", "b", "c", "d"]


@pytest.mark.parametrize("markers", [[-1], [True], [0.0], [1], [0, 0], "0", None])
def test_native_ast_reader_rejects_malformed_ref_metadata(tmp_path, markers):
    ast = parse_dict("func change(x: ref int) {} let x = 1; change(ref x);")
    ast["body"][-1]["explicit_ref_args"] = markers
    work = tmp_path / "ast.json"
    work.write_text(json.dumps(ast), encoding="utf-8")
    for tool in ("aevix-sema", "aevix-backend"):
        result = command(BIN / (tool + SUFFIX), work)
        assert result.returncode != 0
        assert "explicit_ref_args" in result.stderr


@pytest.mark.parametrize("source", ["take(ref);", "take(ref ref x);", "let x = ref value;"])
def test_ref_marker_is_only_allowed_at_the_start_of_an_argument(source):
    result, _ = parse_source(source)
    assert result.returncode != 0


def test_explicit_and_implicit_refs_have_the_same_runtime_behavior():
    source = """
        struct Box { item: int }
        func add(amount: int, x: ref int) { x += amount; }
        func use(x: ref int) { add(2, ref x); add(3, x); }
        hot {
            let count = 0;
            let box = Box { 10 };
            let data = new int[1];
            use(ref count);
            use(ref box.item);
            use(ref data[0]);
            print count, box.item, data[0];
        }
    """
    sema_accepted(source)
    rc, out, err = run_and_capture(source)
    assert rc == 0, err
    assert out == ["5 15 5"]


@pytest.mark.parametrize(("source", "message"), [
    ("func take(v: int) {} let x = 1; take(ref x);", "requires a declared ref parameter"),
    ("let x = 1; print abs(ref x);", "requires a declared ref parameter"),
    ("let x = 1; print to_i64(ref x);", "requires a declared ref parameter"),
    ("func take(v: ref int) {} take(ref 1);", "requires an lvalue argument"),
    ("func take(v: ref int) {} let x = 1; take(ref (x + 1));", "requires an lvalue argument"),
    ("func take(v: ref i64) {} let x: int = 1; take(ref x);", "requires exact storage type"),
    ("func pair(a: ref int, b: ref int) {} let x = 1; pair(ref x, x);", "bound to the same variable"),
    ("enum State { idle } func take(v: ref State) {} take(ref State.idle);", "cannot bind an enum variant"),
    ("func take(v: ref int) {} let x = 1; defer take(ref x);", "defer does not allow explicit ref"),
    ("func take(v: int) {} let x = 1; defer take(ref x);", "defer does not allow explicit ref"),
    ("let h = 0; defer file_close(ref h);", "defer does not allow explicit ref"),
])
def test_explicit_ref_does_not_bypass_call_contracts(source, message):
    assert message in sema_rejected(source)


def test_native_signature_ref_marker_is_rejected(tmp_path):
    source = tmp_path / "call.aev"
    source.write_text("let x: i32 = 1; c_take(ref x);", encoding="utf-8")
    ast = tmp_path / "call.json"
    signatures = tmp_path / "signatures.json"
    signatures.write_text('{"c_take":{"params":["i32"],"result":"void"}}', encoding="utf-8")
    frontend = command(BIN / ("aevix-frontend" + SUFFIX), source, "-o", ast)
    assert frontend.returncode == 0, frontend.stderr
    sema = command(BIN / ("aevix-sema" + SUFFIX), ast, source, "--native-signatures", signatures)
    assert sema.returncode != 0
    assert "explicit ref argument requires a declared ref parameter" in sema.stderr


def test_qualified_import_preserves_ref_markers(tmp_path):
    module = tmp_path / "mutate.aev"
    module.write_text(
        "func add(x: ref int) { x += 2; }\nfunc keep(x: int): int { return x; }\n",
        encoding="utf-8",
    )
    source = tmp_path / "entry.aev"
    prefix = 'import "./mutate.aev" as m;\nlet value = 1;\n'
    source.write_text(prefix + "m.add(ref value); m.add(value); print value;", encoding="utf-8")
    binary = ROOT / ("aevix" + SUFFIX)
    positive = command(binary, "run", source)
    assert positive.returncode == 0, positive.stderr
    assert positive.stdout.splitlines()[-1] == "5"

    source.write_text(prefix + "print m.keep(ref value);", encoding="utf-8")
    negative = command(binary, "check", source)
    assert negative.returncode != 0
    assert "explicit ref argument requires a declared ref parameter" in negative.stderr
