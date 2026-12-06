"""Call a separately compiled C module through the native compiler stages."""

import json
from pathlib import Path
import shutil
import subprocess
import sys

import pytest

from llvm_support import llc_object_args


ROOT = Path(__file__).resolve().parents[2]
BIN = ROOT / "backend" / "build"
pytestmark = pytest.mark.skipif(sys.platform not in ("darwin", "linux"), reason="POSIX native linking")


def command(*args, check=True):
    result = subprocess.run(args, text=True, capture_output=True, timeout=45)
    if check:
        assert result.returncode == 0, (args, result.stderr)
    return result


def source_to_ast(tmp_path, text):
    source, ast = tmp_path / "main.aev", tmp_path / "ast.json"
    source.write_text(text)
    command(BIN / "aevix-frontend", source, "-o", ast)
    return source, ast


def native_driver(tool, source, ast, sidecar, check=True):
    return command(
        BIN / tool, ast, source, "--native-signatures", sidecar, check=check
    )


@pytest.mark.parametrize("level", ["O0", "O2"])
def test_native_scalar_types_match_c_reference(tmp_path, level):
    source, ast = source_to_ast(
        tmp_path,
        """
        let si: i32 = -111;
        let ui: u32 = 4294967295;
        let sl: i64 = -9223372036854775808;
        let ul: u64 = 18446744073709551615;
        let x: f32 = 3.25;
        let y: f64 = 12.5;
        let native_sum = score(si, ui, sl, ul, x, y);
        let unsigned_result: u64 = next_unsigned();
        let narrowed_result: u32 = next_u32();
        let float_result: f32 = next_float();
        let double_result: f64 = next_double();
        let signed_result: i32 = next_i32();
        if (unsigned_result == ul && narrowed_result == ui &&
                float_result == x && double_result == y && signed_result == si) {
            output_score(native_sum);
        } else {
            output_score(to_i64(0));
        }
        """,
    )
    sidecar = tmp_path / "signatures.json"
    signatures = {
        "score": {"params": ["i32", "u32", "i64", "u64", "f32", "f64"], "result": "i64"},
        "output_score": {"params": ["i64"], "result": "void"},
        "next_unsigned": {"params": [], "result": "u64"},
        "next_u32": {"params": [], "result": "u32"},
        "next_float": {"params": [], "result": "f32"},
        "next_double": {"params": [], "result": "f64"},
        "next_i32": {"params": [], "result": "i32"},
    }
    sidecar.write_text(json.dumps(signatures))
    native_driver("aevix-sema", source, ast, sidecar)
    ir = tmp_path / "program.ll"
    ir.write_text(native_driver("aevix-backend", source, ast, sidecar).stdout)
    opt = shutil.which("opt") or "/opt/homebrew/opt/llvm/bin/opt"
    llc = shutil.which("llc") or "/opt/homebrew/opt/llvm/bin/llc"
    optimized = tmp_path / "optimized.ll"
    obj = tmp_path / "program.o"
    command(opt, f"-passes=default<{level}>", "-S", ir, "-o", optimized)
    command(*llc_object_args(llc, optimized, obj))

    module = tmp_path / "score.c"
    module.write_text(
        """
        #include <inttypes.h>
        #include <stdio.h>
        int64_t score(int32_t a, uint32_t b, int64_t c, uint64_t d, float e, double f) {
            return a == -111 && b == UINT32_MAX && c == INT64_MIN && d == UINT64_MAX
                && e == 3.25f && f == 12.5 ? INT64_C(5000000042) : INT64_C(-1);
        }
        void output_score(int64_t value) { printf("%" PRId64 "\\n", value); }
        uint64_t next_unsigned(void) { return UINT64_MAX; }
        uint32_t next_u32(void) { return UINT32_MAX; }
        float next_float(void) { return 3.25f; }
        double next_double(void) { return 12.5; }
        int32_t next_i32(void) { return -111; }
        #ifdef ORACLE
        int main(void) {
            output_score(score(next_i32(), next_u32(), INT64_MIN, next_unsigned(),
                               next_float(), next_double()));
        }
        #endif
        """
    )
    native_object = tmp_path / "score.o"
    command("clang", "-c", module, "-o", native_object)
    native = tmp_path / "native"
    command("clang", obj, native_object, BIN / "runtime.o", "-lm", "-o", native)
    oracle = tmp_path / "oracle"
    command("clang", "-DORACLE", module, "-o", oracle)
    assert command(native).stdout == command(oracle).stdout == "5000000042\n"


@pytest.mark.parametrize(
    ("text", "message"),
    [
        ("stat_score(1);", "argument 1 must be i64"),
        ("stat_score();", "wrong number of arguments"),
        ("let value = stat_score(to_i64(1));", "cannot be used as a value"),
        ("func stat_score() {} stat_score(to_i64(1));", "conflicts with an Aevix function"),
        ("let stat_score = 1;", "conflicts with a global binding"),
    ],
)
def test_native_call_checks_types_and_declaration_collisions(tmp_path, text, message):
    source, ast = source_to_ast(tmp_path, text)
    sidecar = tmp_path / "signatures.json"
    sidecar.write_text('{"stat_score":{"params":["i64"],"result":"void"}}')
    result = native_driver("aevix-sema", source, ast, sidecar, check=False)
    assert result.returncode != 0
    assert message in result.stderr


@pytest.mark.parametrize(
    ("data", "message"),
    [
        ('{"main":{"params":[],"result":"void"}}', "reserved native symbol"),
        ('{"file_close":{"params":[],"result":"void"}}', "reserved native symbol"),
        ('{"work":{"params":["string"],"result":"void"}}', "unsupported native parameter"),
        ('{"work":{"params":["i8"],"result":"void"}}', "unsupported native parameter"),
        ('{"work":{"params":[],"result":"bool"}}', "unsupported native result"),
        ('{"work":{"params":[],"params":[],"result":"void"}}', "duplicate key"),
        ('{"work":{"params":[],"result":"void","other":[]}}', "invalid native signature"),
        ("[" * 50 + "]" * 50, "nested too deeply"),
        (" " * 65537, "exceed 64 KiB"),
    ],
)
def test_both_compiler_stages_reject_bad_native_sidecars(tmp_path, data, message):
    source, ast = source_to_ast(tmp_path, "print 1;")
    sidecar = tmp_path / "signatures.json"
    sidecar.write_text(data)
    for tool in ("aevix-sema", "aevix-backend"):
        result = native_driver(tool, source, ast, sidecar, check=False)
        assert result.returncode != 0
        assert message in result.stderr


def test_native_signatures_are_opt_in_and_reject_duplicate_option(tmp_path):
    source, ast = source_to_ast(tmp_path, "let x: int = 1; take_score(x);")
    sidecar = tmp_path / "signatures.json"
    sidecar.write_text('{"take_score":{"params":["i32"],"result":"void"}}')
    for tool in ("aevix-sema", "aevix-backend"):
        command(BIN / tool, ast, "--native-signatures", sidecar)
        missing = command(BIN / tool, ast, source, check=False)
        assert missing.returncode != 0
        duplicate = command(
            BIN / tool, ast, source, "--native-signatures", sidecar,
            "--native-signatures", sidecar, check=False,
        )
        assert duplicate.returncode != 0
        assert "duplicate compiler option" in duplicate.stderr


@pytest.mark.parametrize(
    ("text", "message"),
    [
        ("take_score(2147483648);", "integer literal out of range for i32"),
        ("let n: u32 = 1; take_score(n);", "argument 1 must be i32"),
        ('let n = "1"; take_score(n);', "argument 1 must be i32"),
    ],
)
def test_native_i32_does_not_accept_implicit_conversions(tmp_path, text, message):
    source, ast = source_to_ast(tmp_path, text)
    sidecar = tmp_path / "signatures.json"
    sidecar.write_text('{"take_score":{"params":["i32"],"result":"void"}}')
    result = native_driver("aevix-sema", source, ast, sidecar, check=False)
    assert result.returncode != 0
    assert message in result.stderr


@pytest.mark.parametrize("native_first", [False, True])
def test_native_diagnostics_keep_nested_source_in_either_flag_order(tmp_path, native_first):
    module = tmp_path / "module.aev"
    module.write_text("\nfunc inner() { take_score(10); }\n")
    source, ast = source_to_ast(
        tmp_path, 'import "module.aev";\nprint unresolved_variable;'
    )
    sidecar = tmp_path / "signatures.json"
    sidecar.write_text('{"take_score":{"params":["i64"],"result":"void"}}')
    native = ("--native-signatures", sidecar)
    machine = ("--json-diagnostics",)
    flags = native + machine if native_first else machine + native
    result = command(BIN / "aevix-sema", ast, source, *flags, check=False)
    assert result.returncode == 1
    diagnostics = json.loads(result.stderr)["diagnostics"]
    mismatch, missing = diagnostics
    assert "argument 1 must be i64" in mismatch["message"]
    assert (mismatch["source"], mismatch["line"]) == (str(module.resolve()), 2)
    assert missing["message"] == "undefined variable"
    assert (missing["source"], missing["line"]) == (str(source.resolve()), 2)


def test_native_collision_points_to_declaring_module(tmp_path):
    module = tmp_path / "module.aev"
    module.write_text("\nfunc take_score() {}\n")
    source, ast = source_to_ast(tmp_path, 'import "module.aev";\nprint 1;')
    sidecar = tmp_path / "signatures.json"
    sidecar.write_text('{"take_score":{"params":[],"result":"void"}}')
    result = command(
        BIN / "aevix-sema", ast, source, "--json-diagnostics",
        "--native-signatures", sidecar, check=False,
    )
    assert result.returncode == 1
    diagnostic, = json.loads(result.stderr)["diagnostics"]
    assert "conflicts with an Aevix function" in diagnostic["message"]
    assert (diagnostic["source"], diagnostic["line"]) == (str(module.resolve()), 2)


def test_bad_native_signature_preserves_json_without_inventing_a_source(tmp_path):
    source, ast = source_to_ast(tmp_path, "print 1;")
    sidecar = tmp_path / "signatures.json"
    sidecar.write_text('{"work":{"params":["u16"],"result":"void"}}')
    result = command(
        BIN / "aevix-sema", ast, source, "--json-diagnostics",
        "--native-signatures", sidecar, check=False,
    )
    assert result.returncode == 1
    assert json.loads(result.stderr)["diagnostics"] == [
        {"severity": "error", "message": "unsupported native parameter type for 'work'"}
    ]
