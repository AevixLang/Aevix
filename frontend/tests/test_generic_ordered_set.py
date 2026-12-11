"""Check ordered generic set behavior with exact-type specialization."""

from pathlib import Path
import tempfile

from test_tagged_enum import BUILD, command, parse_example, run_native_examples


def test_generic_ordered_set_traversal_duplicates_and_epoch_guard():
    run_native_examples({"ordered-set": ("""
import "std:collections" as collections;
let values = collections.new_ordered_set<i64>();
let index: i64 = 10;
while (index >= -10) {
    assert(collections.ordered_set_insert<i64>(ref values, index));
    index -= 1;
}
let zero: i64 = 0;
let negative: i64 = -10;
let positive: i64 = 10;
assert(!collections.ordered_set_insert<i64>(ref values, zero));
assert(collections.ordered_set_remove<i64>(ref values, negative));
assert(collections.ordered_set_remove<i64>(ref values, positive));
assert(!collections.ordered_set_remove<i64>(ref values, positive));
assert(collections.ordered_set_has<i64>(values, zero));
assert(!collections.ordered_set_has<i64>(values, negative));
print collections.ordered_set_len<i64>(values);
print match(collections.ordered_set_at<i64>(values, 0)) { case Option.Some(value) => value, case Option.None => zero };
print match(collections.ordered_set_at<i64>(values, 18)) { case Option.Some(value) => value, case Option.None => zero };
epoch { print collections.ordered_set_clear<i64>(ref values); }
let floats = collections.new_ordered_set<f64>();
let fzero: f64 = 0.0;
let nan = fzero / fzero;
assert(collections.ordered_set_insert<f64>(ref floats, -fzero));
assert(!collections.ordered_set_insert<f64>(ref floats, fzero));
assert(!collections.ordered_set_insert<f64>(ref floats, nan));
assert(!collections.ordered_set_has<f64>(floats, nan));
assert(!collections.ordered_set_remove<f64>(ref floats, nan));
print collections.ordered_set_len<f64>(floats);
assert(collections.ordered_set_clear<i64>(ref values));
print collections.ordered_set_len<i64>(values);
""", "19\n-9\n9\nfalse\n1\n0\n")})


def test_set_operations_reject_an_unordered_user_record():
    code = """
import "std:collections" as collections;
struct Entry { score: int }
let entries = collections.new_ordered_set<Entry>();
print collections.ordered_set_insert<Entry>(ref entries, Entry { 1 });
"""
    with tempfile.TemporaryDirectory() as work:
        source, tree = parse_example(Path(work), code)
        result = command(BUILD / "aevix-sema", tree, source, cwd=Path(work))
        assert result.returncode == 1, result.stderr.decode(errors="replace")
        assert any(token in result.stderr.lower() for token in (b"equal", b"comparison", b"operand", b"comparable")), result.stderr
