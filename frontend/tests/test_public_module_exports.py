"""Opt-in public interfaces keep private names and imported dependencies local."""

import pytest

from test_tagged_enum import BUILD, CC, LLC, command, run_native_examples, success
from llvm_support import llc_object_args


PROVIDER = """
func helper(): int { return 7; }
pub func answer(): int { return helper(); }
"""


def check_module(tmp_path, source, modules, diagnostic=None):
    for name, value in modules.items():
        (tmp_path / name).write_text(value)
    path, tree = tmp_path / "main.aev", tmp_path / "main.json"
    path.write_text(source)
    frontend = command(BUILD / "aevix-frontend", path, "-o", tree, cwd=tmp_path)
    if frontend.returncode:
        assert diagnostic and diagnostic.encode() in frontend.stderr, frontend.stderr
        return None
    sema = command(BUILD / "aevix-sema", tree, path, cwd=tmp_path)
    if diagnostic:
        assert sema.returncode and diagnostic.encode() in sema.stderr, sema.stderr
        return None
    assert sema.returncode == 0, sema.stderr
    ir = tmp_path / "program.ll"
    ir.write_bytes(success(BUILD / "aevix-backend", tree, path, cwd=tmp_path))
    obj, binary = tmp_path / "program.o", tmp_path / "program"
    success(*llc_object_args(LLC, ir, obj), cwd=tmp_path)
    success(CC, obj, BUILD / "runtime.o", "-lm", "-o", binary, cwd=tmp_path)
    return success(binary, cwd=tmp_path)


def test_legacy_pub_identifier_still_works():
    run_native_examples({"legacy-pub-name": ("let pub = 17; print pub;\n", "17\n")})


def test_independent_private_helpers_and_generic_exports(tmp_path):
    modules = {
        "one.aev": PROVIDER + "pub func keep<T>(x:T):T { return x; }\n",
        "two.aev": PROVIDER.replace("return 7;", "return 11;"),
    }
    source = '''import "one.aev" as one;
import "two.aev" as two;
print one.answer(), two.answer(), one.keep<string>("kept");
'''
    assert check_module(tmp_path, source, modules) == b"7 11 kept\n"


@pytest.mark.parametrize("source", [
    'import "one.aev"; print helper();',
    'import "one.aev" as one; print one.helper();',
])
def test_private_function_is_unreachable_from_importer(tmp_path, source):
    check_module(tmp_path, source, {"one.aev": PROVIDER}, "undefined function")


def test_nested_dependency_is_not_reexported(tmp_path):
    modules = {
        "dependency.aev": "func dependency_value(): int { return 13; }\n",
        "wrapper.aev": '''import "dependency.aev" as dep;
pub func call(): int { return dep.dependency_value(); }
''',
    }
    good = '''import "wrapper.aev" as wrapper;
import "dependency.aev";
print wrapper.call(), dependency_value();
'''
    assert check_module(tmp_path, good, modules) == b"13 13\n"
    check_module(tmp_path, 'import "wrapper.aev" as wrapper; print wrapper.dep__dependency_value();',
                 modules, "undefined function")


def test_public_signature_cannot_expose_private_type(tmp_path):
    modules = {"one.aev": 'struct Hidden { v: int } pub func leak(): Hidden { return Hidden { 1 }; }'}
    check_module(tmp_path, 'import "one.aev" as one; print 1;', modules, "public declaration uses non-exported type Hidden")
