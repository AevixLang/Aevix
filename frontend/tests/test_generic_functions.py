"""Explicit generic functions reuse ordinary checked concrete function lowering."""
import json

import pytest

from test_tagged_enum import BUILD, command, parse_example, run_native_examples


DECL = """
func identity<T>(value: T): T {
    let copy: T = value;
    return copy;
}
"""


def test_generic_functions_native_debug_and_optimized():
    run_native_examples({
        "multiple-concrete-identities": (DECL + """
func first<T>(items: T[]): Option<T> {
    if (len(items) == 0) { return Option<T>.None; }
    return Option<T>.Some(items[0]);
}
let names: string[] = ["one", "two"];
let numbers: int[] = [7, 9];
print identity<int>(42), identity<string>("text");
print match(first<string>(names)) {case Option.Some(s) => s, case Option.None => "-"};
print match(first<int>(numbers)) {case Option.Some(n) => n, case Option.None => 0};
""", "42 text\none\n7\n"),
        "generic-forwarding": (DECL + """
func forward<T>(value: T): T { return identity<T>(value); }
func repeat_value<T>(remaining: int, value: T): T {
    if (remaining == 0) { return value; }
    return repeat_value<T>(remaining - 1, value);
}
print forward<string>("same"), repeat_value<int>(2, 13);
""", "same 13\n"),
    })


def test_namespaced_generic_function_interns_repeated_calls(tmp_path):
    (tmp_path / "identity.aev").write_text(DECL)
    src, tree = parse_example(tmp_path, """
import "identity.aev" as library;
print library.identity<int>(4);
print library.identity<int>(9);
print library.identity<string>("text");
""")
    ast = json.loads(tree.read_text())
    functions = [node for node in ast["body"] if node["type"] == "FuncDecl"]
    assert len(functions) == 2, functions
    assert {node["return_type"] for node in functions} == {"int", "string"}
    result = command(BUILD / "aevix-sema", tree, src, cwd=tmp_path)
    assert result.returncode == 0, result.stderr


@pytest.mark.parametrize(("code", "reason"), [
    (DECL + 'print identity<int>("text");', "argument"),
    ("""
func escape<T>(value: T): T {
    let result: T = value;
    epoch {
        result = arg(0) + "-temporary";
    }
    return result;
}
print escape<string>("permanent");
""", "assigned outside its epoch"),
])
def test_generic_function_does_not_skip_checks(tmp_path, code, reason):
    source, tree = parse_example(tmp_path, code)
    result = command(BUILD / "aevix-sema", tree, source, cwd=tmp_path)
    assert result.returncode != 0
    assert reason.encode() in result.stderr, result.stderr


def test_generic_diagnostics_connect_the_argument_and_declaration(tmp_path):
    declaration = tmp_path / "generic library.aev"
    declaration.write_text("pub func identity<T>(value: T): T { return value; }\n")
    src, tree = parse_example(tmp_path, """
import "generic library.aev" as library;
print library.identity<int>("wrong");
""")
    ast = json.loads(tree.read_text())
    assert ast["schemaVersion"] == 9
    assert "generic_origins" not in ast
    sidecar = json.loads((tmp_path / "main.json.sources.json").read_text())
    assert any(o["decl_path"] == str(declaration.resolve()) and o["use_line"] == 3
               for o in sidecar["generic_origins"])
    result = command(BUILD / "aevix-sema", tree, src, "--json-diagnostics", cwd=tmp_path)
    assert result.returncode == 1, result.stderr
    diagnostics = json.loads(result.stderr)["diagnostics"]
    mismatch = next(d for d in diagnostics if "argument type mismatch" in d["message"])
    assert mismatch["source"] == str(src.resolve()) and mismatch["line"] == 3
    assert "argument 1 expects 'int'" in mismatch["message"]
    assert f"declared at {declaration.resolve()}:1:" in mismatch["message"]


def test_generic_body_errors_point_back_to_the_root_instantiation(tmp_path):
    (tmp_path / "epochs.aev").write_text("""
pub func invalid<T>(value: T): T {
    let result: T = value;
    epoch {
        result = arg(0) + "-temporary";
    }
    return result;
}
""")
    src, tree = parse_example(tmp_path, 'import "epochs.aev" as epochs;\nprint epochs.invalid<string>("permanent");\n')
    result = command(BUILD / "aevix-sema", tree, src, "--json-diagnostics", cwd=tmp_path)
    assert result.returncode == 1, result.stderr
    diagnostics = json.loads(result.stderr)["diagnostics"]
    escape = next(d for d in diagnostics if "assigned outside its epoch" in d["message"])
    assert escape["source"] == str((tmp_path / "epochs.aev").resolve())
    assert "while checking" in escape["message"]
    assert f"instantiated from {src.resolve()}:2:" in escape["message"]
