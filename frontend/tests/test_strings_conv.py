"""
String conversion & escape integration tests: \n \t \\ \" escapes, to_int/
to_float/to_str, substr, and the min/max/abs math helpers. Full pipeline.
"""
import random
import re

from test_arrays import run_and_capture


# --- escape sequences ---

def test_escape_newline():
    ec, out, err = run_and_capture('print "a\\nb";\n')
    assert ec == 0, err
    assert out == ["a", "b"]


def test_escape_tab():
    ec, out, err = run_and_capture('print "a\\tb";\n')
    assert ec == 0, err
    assert out == ["a\tb"]


def test_escape_backslash():
    ec, out, err = run_and_capture('print "a\\\\b";\n')
    assert ec == 0, err
    assert out == ["a\\b"]


def test_escape_quote():
    ec, out, err = run_and_capture('print "say \\"hi\\"";\n')
    assert ec == 0, err
    assert out == ['say "hi"']


def test_escape_counts_in_length():
    ec, out, err = run_and_capture('print len("ab\\ncd");\n')
    assert ec == 0, err
    assert out == ["5"]


def test_escape_carriage_return_by_length():
    ec, out, err = run_and_capture('print len("a\\rb");\n')
    assert ec == 0, err
    assert out == ["3"]


def test_unknown_escape_kept_verbatim():
    ec, out, err = run_and_capture('print len("a\\zb");\n')
    assert ec == 0, err
    assert out == ["4"]


def test_multiple_escapes_and_concat():
    ec, out, err = run_and_capture('print "x\\n" + "y\\t" + "z";\n')
    assert ec == 0, err
    assert out == ["x", "y\tz"]


# --- to_int ---

def test_to_int_basic():
    ec, out, err = run_and_capture('print to_int("42") + 1;\n')
    assert ec == 0, err
    assert out == ["43"]


def test_to_int_negative():
    ec, out, err = run_and_capture('print to_int("-17");\n')
    assert ec == 0, err
    assert out == ["-17"]


def test_to_int_stops_at_non_digit():
    ec, out, err = run_and_capture('print to_int("  7abc");\n')
    assert ec == 0, err
    assert out == ["7"]


def test_to_int_empty_zero():
    ec, out, err = run_and_capture('print to_int("");\n')
    assert ec == 0, err
    assert out == ["0"]


def test_to_int_decimal_truncates():
    ec, out, err = run_and_capture('print to_int("3.14");\n')
    assert ec == 0, err
    assert out == ["3"]


# --- to_float ---

def test_to_float_basic():
    ec, out, err = run_and_capture('print to_float("3.5") + 1.0;\n')
    assert ec == 0, err
    assert out == ["4.500000"]


def test_to_float_negative():
    ec, out, err = run_and_capture('print to_float("-2.25");\n')
    assert ec == 0, err
    assert out == ["-2.250000"]


def test_to_float_exponent():
    ec, out, err = run_and_capture('print to_float("1e3");\n')
    assert ec == 0, err
    assert out == ["1000.000000"]


# --- to_str ---

def test_to_str_int():
    ec, out, err = run_and_capture('let s = to_str(42); print s; print len(s);\n')
    assert ec == 0, err
    assert out == ["42", "2"]


def test_to_str_concat():
    ec, out, err = run_and_capture('print "n=" + to_str(5) + "!";\n')
    assert ec == 0, err
    assert out == ["n=5!"]


def test_to_str_float():
    ec, out, err = run_and_capture('print to_str(3.5);\n')
    assert ec == 0, err
    assert out == ["3.500000"]


def test_to_str_negative_int():
    ec, out, err = run_and_capture('print to_str(-12);\n')
    assert ec == 0, err
    assert out == ["-12"]


def test_to_str_built_line_with_escape():
    ec, out, err = run_and_capture(
        'let line = "v=" + to_str(9) + "\\n"; print line;\n'
    )
    assert ec == 0, err
    assert out == ["v=9", ""]


# --- substr ---

def test_substr_middle():
    ec, out, err = run_and_capture('print substr("hello", 1, 3);\n')
    assert ec == 0, err
    assert out == ["ell"]


def test_substr_to_end():
    ec, out, err = run_and_capture('print substr("hello", 1, 100);\n')
    assert ec == 0, err
    assert out == ["ello"]


def test_substr_from_start():
    ec, out, err = run_and_capture('print substr("hello", 0, 2);\n')
    assert ec == 0, err
    assert out == ["he"]


def test_substr_past_end_empty():
    ec, out, err = run_and_capture('print len(substr("hello", 10, 3));\n')
    assert ec == 0, err
    assert out == ["0"]


def test_substr_negative_start_clamped():
    ec, out, err = run_and_capture('print substr("abc", -1, 2);\n')
    assert ec == 0, err
    assert out == ["ab"]


def test_substr_concat_roundtrip():
    ec, out, err = run_and_capture(
        'let s = substr("hello", 1, 2) + substr("hello", 0, 1); print s;\n'
    )
    assert ec == 0, err
    assert out == ["elh"]


# --- min / max / abs ---

def test_min_max_int():
    ec, out, err = run_and_capture('print min(3, 7); print max(3, 7);\n')
    assert ec == 0, err
    assert out == ["3", "7"]


def test_min_max_float():
    ec, out, err = run_and_capture('print min(2.5, 1.5); print max(2.5, 1.5);\n')
    assert ec == 0, err
    assert out == ["1.500000", "2.500000"]


def test_min_max_mixed_promotes():
    ec, out, err = run_and_capture('print min(3, 4.0); print max(3, 4.0);\n')
    assert ec == 0, err
    assert out == ["3.000000", "4.000000"]


def test_abs_int():
    ec, out, err = run_and_capture('print abs(-5); print abs(5);\n')
    assert ec == 0, err
    assert out == ["5", "5"]


def test_abs_float():
    ec, out, err = run_and_capture('print abs(-2.5);\n')
    assert ec == 0, err
    assert out == ["2.500000"]


def test_min_max_abs_in_expressions():
    ec, out, err = run_and_capture(
        'let n = min(10, max(2, 8)); print n; print n + abs(-4);\n'
    )
    assert ec == 0, err
    assert out == ["8", "12"]


# --- string builtins ---

def test_trim():
    ec, out, err = run_and_capture('print trim("  hi  ");\n')
    assert ec == 0, err
    assert out == ["hi"]


def test_upper():
    ec, out, err = run_and_capture('print upper("hello");\n')
    assert ec == 0, err
    assert out == ["HELLO"]


def test_lower():
    ec, out, err = run_and_capture('print lower("HELLO");\n')
    assert ec == 0, err
    assert out == ["hello"]


def test_contains_true():
    ec, out, err = run_and_capture('print contains("hello", "ell");\n')
    assert ec == 0, err
    assert out == ["true"]


def test_contains_false():
    ec, out, err = run_and_capture('print contains("hello", "xyz");\n')
    assert ec == 0, err
    assert out == ["false"]


def test_replace():
    ec, out, err = run_and_capture('print replace("hello", "l", "r");\n')
    assert ec == 0, err
    assert out == ["herro"]


def test_startswith_true():
    ec, out, err = run_and_capture('print startswith("hello", "he");\n')
    assert ec == 0, err
    assert out == ["true"]


def test_startswith_false():
    ec, out, err = run_and_capture('print startswith("hello", "lo");\n')
    assert ec == 0, err
    assert out == ["false"]


def test_endswith_true():
    ec, out, err = run_and_capture('print endswith("hello", "lo");\n')
    assert ec == 0, err
    assert out == ["true"]


def test_endswith_false():
    ec, out, err = run_and_capture('print endswith("hello", "he");\n')
    assert ec == 0, err
    assert out == ["false"]


def test_predicates_are_bool_in_conditions():
    "The three string predicates are bool, so they drop straight into if/while."
    ec, out, err = run_and_capture(
        'func main() {\n'
        '    if (startswith("hello", "he")) { print "prefix"; }\n'
        '    if (contains("hello", "zz")) { print "unexpected"; }\n'
        '    let found = endswith("hello", "lo");\n'
        '    if (found) { print "suffix"; }\n'
        '}\n'
        'main();\n'
    )
    assert ec == 0, err
    assert out == ["prefix", "suffix"]


def test_char_at():
    ec, out, err = run_and_capture('print char_at("abc", 1);\n')
    assert ec == 0, err
    assert out == ["b"]


def test_assert_ok():
    ec, out, err = run_and_capture('assert(1); print "ok";\n')
    assert ec == 0, err
    assert out == ["ok"]


def test_assert_fail():
    ec, out, err = run_and_capture('assert(0); print "bad";\n')
    assert ec != 0

def test_to_int_matches_bounded_ascii_prefix_oracle():
    values = [
        "", "-", "+", "+1", "  -", "\t\r\n-0xyz", "  7abc", "3.14", "1e2",
        "١", "１２", "1١", "\u00a012", "-١", "2147483647x", "-2147483648x",
        "2147483648", "-2147483649", "4294967297", "-4294967297",
        "999999999999999999999999999999", "-999999999999999999999999999999",
        "0" * 100 + "2147483647", "-0002147483648", "-0002147483649",
    ]
    rng = random.Random(901)
    for _ in range(150):
        number = rng.randint(-(1 << 33), 1 << 33)
        values.append(rng.choice(["", " \t"]) + str(number) + rng.choice(["", "x", ".5", "é"]))

    def oracle(value):
        prefix = re.match(rb"[ \t\r\n]*(-?[0-9]+)", value.encode("utf-8"))
        number = int(prefix.group(1)) if prefix else 0
        return str(number if -(1 << 31) <= number < (1 << 31) else 0)

    ec, out, err = run_and_capture('''
        let i = 0;
        while (i < argc()) {
            print to_int(arg(i));
            i += 1;
        }
        let bytes = new u8[4];
        bytes[0] = to_u8(49);
        bytes[1] = to_u8(50);
        bytes[2] = to_u8(0);
        bytes[3] = to_u8(57);
        print to_int(string_from_bytes(bytes, 4));
    ''', args=tuple(values))
    assert ec == 0, err
    assert out == [oracle(value) for value in values] + ["12"]
