"""Native-runtime tests for the bounded JSON validator and its byte primitive."""

import subprocess
from pathlib import Path

import pytest

from test_arrays import run_and_capture


ROOT = Path(__file__).resolve().parents[2]


def _validate_cases(tmp_path, cases, require_object=False):
    for i, (document, *_) in enumerate(cases):
        (tmp_path / f"{i}.json").write_bytes(document)
    method = "json_validate_object" if require_object else "json_validate"
    src = (
        'import "std:json" as json;\n'
        "let i = 0;\n"
        "while (i < argc()) {\n"
        f"    let result = json.{method}(read(arg(i)));\n"
        "    print result.ok, result.offset, result.error;\n"
        "    i += 1;\n"
        "}\n"
    )
    args = tuple(str(tmp_path / f"{i}.json") for i in range(len(cases)))
    ec, out, err = run_and_capture(src, args=args)
    assert ec == 0, err
    assert out == [
        f"{str(ok).lower()} {offset} {code}"
        for _, ok, offset, code in cases
    ]


def test_json_valid_document_kinds_and_escapes(tmp_path):
    payloads = [
        b"{}",
        b"[]",
        b"null",
        b"true",
        b"false",
        b"123456789012345678901234567890",
        b" \t -0.5E-12\r\n ",
        rb'"\"\\\/\b\f\n\r\t\u0000\u123a"',
        b'{"a":[true,null,0,{"b":false}],"a":99}',
        '{"string":"Привет 🌸","漢字":"é"}'.encode(),
    ]
    _validate_cases(tmp_path, [(p, True, len(p), 0) for p in payloads])


def test_json_diagnostic_offsets(tmp_path):
    cases = [
        (b"", False, 0, 1),
        (b" \t", False, 2, 1),
        (b"[", False, 1, 1),
        (b"tru", False, 3, 1),
        (b"true false", False, 5, 4),
        (b'"a', False, 2, 2),
        (rb'"\q"', False, 2, 2),
        (rb'"\u123"', False, 6, 2),
        (b"01", False, 1, 3),
        (b"-", False, 1, 3),
        (b"1.", False, 2, 3),
        (b"1e+", False, 3, 3),
        (b'{"x":[1,]}', False, 8, 1),
        (b'{"x":0,}', False, 7, 1),
        (b'{"key":"\xc3("}', False, 8, 2),
        (b'"\xed\xa0\x80"', False, 1, 2),
        (b'"\xf4\x90\x80\x80"', False, 1, 2),
        (b'"\xf0\x80\x80\x80"', False, 1, 2),
        (b'"\xc0\x80"', False, 1, 2),
        (b'"\x80"', False, 1, 2),
    ]
    cases += [(b'"' + bytes([b]) + b'"', False, 1, 2) for b in range(32)]
    _validate_cases(tmp_path, cases)


def test_json_document_and_nesting_limits(tmp_path):
    max_size = 1 << 20
    limit_depth = b"[" * 64 + b"]" * 64
    too_deep = b"[" * 65 + b"]" * 65
    limit_bytes = b"0" + b" " * (max_size - 1)
    too_long = limit_bytes + b" "
    _validate_cases(tmp_path, [
        (limit_depth, True, len(limit_depth), 0),
        (too_deep, False, 64, 5),
        (limit_bytes, True, max_size, 0),
        (too_long, False, max_size, 6),
    ])


def test_json_object_root_wrapper(tmp_path):
    _validate_cases(tmp_path, [
        (b" {}", True, 3, 0),
        (b" []", False, 1, 7),
        (b" [", False, 2, 1),
    ], require_object=True)


def test_json_api_passes_cli_semantic_analysis(tmp_path):
    src = tmp_path / "input.aev"
    src.write_text(
        'import "std:json" as json;\n'
        'let result = json.json_validate_object("{}");\n'
        'assert(result.ok);\n',
        encoding="utf-8",
    )
    result = subprocess.run(
        [ROOT / "aevix", "check", src],
        cwd=tmp_path, capture_output=True, text=True, timeout=30,
    )
    assert result.returncode == 0, result.stdout + result.stderr


def test_byte_at_is_unsigned_and_bounds_checked(tmp_path):
    fixture = tmp_path / "bytes.bin"
    fixture.write_bytes(bytes([0, 255]))
    ec, out, err = run_and_capture(
        'let s = read(arg(0));\n'
        'print byte_at(s, -1), byte_at(s, 0), byte_at(s, 1), byte_at(s, 2);\n'
        'let index: i32 = 1;\n'
        'print byte_at("é", 0), byte_at("é", index), byte_at("", 0);\n',
        args=(str(fixture),),
    )
    assert ec == 0, err
    assert out == ["-1 0 255 -1", "195 169 -1"]


@pytest.mark.parametrize(("expr", "message"), [
    ('byte_at("x")', "expects two arguments"),
    ('byte_at(42, 0)', "first argument must be a string"),
    ('byte_at("x", true)', "second argument must be an int"),
    ('byte_at("x", 4294967296)', "out of range"),
])
def test_byte_at_rejects_bad_calls(tmp_path, expr, message):
    src = tmp_path / "input.aev"
    src.write_text(f"print {expr};\n", encoding="utf-8")
    result = subprocess.run(
        [ROOT / "aevix", "check", src],
        cwd=tmp_path, capture_output=True, text=True, timeout=30,
    )
    assert result.returncode != 0
    assert message in result.stdout + result.stderr
