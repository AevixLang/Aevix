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
