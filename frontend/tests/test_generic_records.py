"""Explicit type arguments specialize nominal records before ordinary checking."""
import json

import pytest

from test_tagged_enum import BUILD, command, parse_example, run_native_examples


DECL = "struct Pair<T,U> { left: T, right: U }\n"


def test_specialized_records_run_in_debug_and_optimized():
    run_native_examples({
        "record-specialization": (DECL + """
let a: Pair<int,string> = Pair<int,string> { 7, "hello" };
let b = Pair<string,int> { "two", 8 };
let c = Pair<int,string> { 9, "reuse" };
print a.left, a.right;
print b.left, b.right;
print c.left, c.right;
""", "7 hello\ntwo 8\n9 reuse\n"),
        "old-less-than": ("let left=3; let right=7; if (left<right) {print right;}\n", "7\n"),
    })


def test_namespaced_generics_intern_concrete_types(tmp_path):
    (tmp_path / "pair.aev").write_text(DECL)
    source, tree = parse_example(tmp_path, """
import "pair.aev" as collections;
let a = collections.Pair<int,string> { 7, "one" };
let b: collections.Pair<int,string> = collections.Pair<int,string> { 8, "two" };
let c = collections.Pair<string,int> { "three", 9 };
""")
    ast = json.loads(tree.read_text())
    records = [node for node in ast["body"] if node["type"] == "StructDecl"]
    assert len(records) == 2
    assert len({node["name"] for node in records}) == 2
    result = command(BUILD / "aevix-sema", tree, source, cwd=tmp_path)
    assert result.returncode == 0, result.stderr


@pytest.mark.parametrize(("code", "reason"), [
    (DECL + "let x = Pair<int> { 5, 6 };", "wrong number of type arguments"),
    ("struct Box<T,T> { value: T }", "invalid or duplicate type parameter"),
    ("struct Option<T> { value: T }", "built-in generic record name is reserved"),
])
def test_generic_record_not_materialized_if_invalid(tmp_path, code, reason):
    source = tmp_path / "example.aev"
    tree = tmp_path / "ast.json"
    source.write_text(code)
    result = command(BUILD / "aevix-frontend", source, "-o", tree, cwd=tmp_path)
    assert result.returncode != 0
    assert reason.encode() in result.stderr, result.stderr
    assert not tree.exists()


@pytest.mark.parametrize(("code", "reason"), [
    (DECL + """
let x = Pair<int,string> { 7, "hello" };
let y = Pair<string,int> { "two", 8 };
x = y;
""", "incompatible type"),
    ("""
struct Box<T> { value: T }
let outside = Box<string> { "saved" };
epoch {
  let scratch = arg(0) + "-temp";
  outside = Box<string> { scratch };
}
print outside.value;
""", "assigned outside its epoch"),
])
def test_specializations_obey_normal_type_and_lifetime_checks(tmp_path, code, reason):
    source, tree = parse_example(tmp_path, code)
    result = command(BUILD / "aevix-sema", tree, source, cwd=tmp_path)
    assert result.returncode != 0
    assert reason.encode() in result.stderr, result.stderr
