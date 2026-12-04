"""Native typed JSON (not just syntax checking)."""

import json

import pytest

from test_arrays import run_and_capture


@pytest.mark.parametrize("text,key,expected", [
    ('{"items":[null,false,true,"🌸","\\ud83c\\udf38",9223372036854775807]}', "items",
     ['0 2', '0 6', '0 false', '0 true', '0 0 true 🌸', '0 9223372036854775807', '8', '9']),
    ('{"\\u0069tems":[null,false,true,"🌸","\\ud83c\\udf38",-9223372036854775808]}', "items",
     ['0 2', '0 6', '0 false', '0 true', '0 0 true 🌸', '0 -9223372036854775808', '8', '9']),
])
def test_typed_json_nested(tmp_path, text, key, expected):
    path = tmp_path / "nested.json"
    path.write_text(text, encoding="utf-8")
    ec, out, err = run_and_capture('''
        import "std:json" as json;
        let text = read(arg(0));
        let root = json.json_parse(text);
        let items = json.json_field(text, root, arg(1));
        print items.error, items.kind;
        let null_item = json.json_index(text, items, 0);
        print null_item.error, null_item.kind;
        let a = json.json_as_bool(text, json.json_index(text, items, 1));
        let b = json.json_as_bool(text, json.json_index(text, items, 2));
        print a.error, a.value;
        print b.error, b.value;
        let raw = json.json_as_string(text, json.json_index(text, items, 3));
        let escaped = json.json_as_string(text, json.json_index(text, items, 4));
        print raw.error, escaped.error, raw.value == escaped.value, escaped.value;
        let integer = json.json_as_i64(text, json.json_index(text, items, 5));
        print integer.error, json.json_i64(integer.value);
        let beyond = json.json_index(text, items, 6);
        let wrong = json.json_as_string(text, null_item);
        print beyond.error;
        print wrong.error;
    ''', args=(str(path), key))
    assert ec == 0, err
    assert out == expected


def test_typed_json_errors_and_codepoints(tmp_path):
    text = (
        '{"p":9223372036854775808,"n":-9223372036854775809,"f":1.0,"e":1e2,'
        '"surrogate":"\\ud802","zero":"\\u0000","accent":"\\u00e9",'
        '"chinese":"\\u4e2d","same":1,"\\u0073ame":2}'
    )
    path = tmp_path / "edges.json"
    path.write_text(text, encoding="utf-8")
    ec, out, err = run_and_capture('''
        import "std:json" as json;
        let text = read(arg(0));
        let root = json.json_parse(text);
        let syntax = json.json_validate(text);
        print root.error, syntax.ok;
        let result_1 = json.json_as_i64(text, json.json_field(text, root, "p"));
        print result_1.error;
        let result_2 = json.json_as_i64(text, json.json_field(text, root, "n"));
        print result_2.error;
        let result_3 = json.json_as_i64(text, json.json_field(text, root, "f"));
        print result_3.error;
        let result_4 = json.json_as_i64(text, json.json_field(text, root, "e"));
        print result_4.error;
        let result_5 = json.json_as_string(text, json.json_field(text, root, "surrogate"));
        print result_5.error;
        let zero = json.json_as_string(text, json.json_field(text, root, "zero"));
        let quoted = json.json_quote(zero.value);
        print zero.error, len(zero.value), byte_at(zero.value, 0), quoted.value;
        let result_6 = json.json_as_string(text, json.json_field(text, root, "accent"));
        print result_6.value;
        let result_7 = json.json_as_string(text, json.json_field(text, root, "chinese"));
        print result_7.value;
        let result_8 = json.json_field(text, root, "same");
        print result_8.error;
        let result_9 = json.json_field(text, root, "missing");
        print result_9.error;
        let result_10 = json.json_parse("true false");
        print result_10.error;
        print json.json_bool(false), json.json_bool(true);
    ''', args=(str(path),))
    assert ec == 0, err
    assert out == [
        '0 true', '10', '10', '10', '10', '11', r'0 1 0 "\u0000"', 'é', '中', '12', '8', '4', 'false true',
    ]


def test_json_quote_round_trip_limits_and_invalid_utf8(tmp_path):
    value = 'escape "\\\t\na\x00 🌸'
    good = tmp_path / "text"
    good.write_bytes(value.encode("utf-8"))
    bad = tmp_path / "invalid"
    bad.write_bytes(b"\xff")
    too_long = tmp_path / "big"
    too_long.write_bytes(b"\x00" * 180000)
    ec, out, err = run_and_capture('''
        import "std:json" as json;
        let raw = read(arg(0));
        let quoted = json.json_quote(raw);
        let restored = json.json_as_string(quoted.value, json.json_parse(quoted.value));
        print quoted.error, restored.error, restored.value == raw;
        print quoted.value;
        let result_11 = json.json_quote(read(arg(1)));
        print result_11.error;
        let result_12 = json.json_quote(read(arg(2)));
        print result_12.error;
    ''', args=tuple(str(x) for x in (good, bad, too_long)))
    assert ec == 0, err
    assert out[0] == "0 0 true"
    assert json.loads(out[1]) == value
    assert out[2:] == ["11", "6"]
