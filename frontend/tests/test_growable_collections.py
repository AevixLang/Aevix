"""Grow, inspect and sort lists through the native project toolchain."""

import json

from test_file_streams import run_stream


def assert_finished(result):
    assert result.returncode == 0, (result.stdout, result.stderr)
    assert result.stdout.splitlines()[-1] == "42"


def test_integer_list_growth_order_sort_and_bounds(tmp_path):
    result = run_stream(tmp_path, '''
import "std:collections" as c;
func verify() {
    let xs = c.list_int_new();
    assert(c.list_int_len(xs) == 0);
    let initial = c.list_int_pop(xs);
    assert(!initial.found);
    assert(c.list_int_sort(xs));
    let i = 0;
    while (i < 257) {
        assert(c.list_int_push(xs, 128 - i));
        i += 1;
    }
    assert(c.list_int_len(xs) == 257);
    let first = c.list_int_get(xs, 0);
    let zero = c.list_int_get(xs, 128);
    let missing = c.list_int_get(xs, -1);
    let end = c.list_int_get(xs, 257);
    assert(first.found && first.value == 128);
    assert(zero.found && zero.value == 0);
    assert(!missing.found && !end.found);
    assert(!c.list_int_set(xs, 257, 17));
    assert(c.list_int_sort(xs));
    i = 0;
    while (i < 257) {
        let v = c.list_int_get(xs, i);
        assert(v.found && v.value == i - 128);
        i += 1;
    }
    assert(c.list_int_set(xs, 256, 999));
    let top = c.list_int_pop(xs);
    assert(top.found && top.value == 999);
    assert(c.list_int_len(xs) == 256);
    assert(c.list_int_clear(xs));
    assert(c.list_int_push(xs, -23));
    assert(c.list_int_sort(xs));
    let reused = c.list_int_get(xs, 0);
    assert(reused.found && reused.value == -23);
}
verify();
print 42;
''')
    assert_finished(result)


def test_string_list_growth_and_unsigned_byte_sort(tmp_path):
    values = ["月", "ño", "z", "", "ab", "a", "Z", "a", "é", "日本"]
    indexed = sorted(values, key=lambda value: value.encode("utf-8"))
    add = "\n".join(
        f"assert(c.list_str_push(xs, {json.dumps(value, ensure_ascii=False)}));"
        for value in values
    )
    expected = ", ".join(json.dumps(value, ensure_ascii=False) for value in indexed)
    result = run_stream(tmp_path, f'''
import "std:collections" as c;
let xs = c.list_str_new();
{add}
assert(c.list_str_sort(xs));
let expected = [{expected}];
let i = 0;
while (i < len(expected)) {{
    let entry = c.list_str_get(xs, i);
    assert(entry.found && entry.value == expected[i]);
    i += 1;
}}
let last = c.list_str_pop(xs);
assert(last.found && last.value == expected[len(expected) - 1]);
assert(c.list_str_set(xs, 0, "replaced"));
let replaced = c.list_str_get(xs, 0);
assert(replaced.found && replaced.value == "replaced");
assert(c.list_str_clear(xs));
let empty = c.list_str_pop(xs);
assert(!empty.found);
print 42;
''')
    assert_finished(result)


def test_lists_refuse_backing_changes_in_another_epoch(tmp_path):
    result = run_stream(tmp_path, '''
import "std:collections" as c;
let outer = c.list_int_new();
let words = c.list_str_new();
for i in 0..<8 { assert(c.list_int_push(outer, i)); }
assert(c.list_str_push(words, "old"));
epoch {
    let value = "new" + arg(0);
    assert(!c.list_int_push(outer, 9));
    assert(!c.list_str_push(words, value));
    assert(!c.list_str_set(words, 0, value));
    assert(!c.list_int_sort(outer));
    assert(!c.list_int_clear(outer));
    let disallowed = c.list_int_pop(outer);
    assert(!disallowed.found && c.list_int_len(outer) == 0);
    let kept = c.list_str_get(words, 0);
    assert(!kept.found);
    let local = c.list_str_new();
    assert(c.list_str_push(local, value));
    let same = c.list_str_get(local, 0);
    assert(same.found && same.value == value);
    epoch {
        assert(!c.list_str_push(local, "nested"));
    }
    assert(c.list_str_push(local, "same owner"));
}
epoch {
    assert(!c.list_int_push(outer, 9));
    let sibling = c.list_int_new();
    assert(c.list_int_push(sibling, 42));
}
assert(c.list_int_len(outer) == 8);
assert(c.list_int_push(outer, 9));
assert(c.list_int_len(outer) == 9);
let preserved = c.list_str_get(words, 0);
assert(preserved.found && preserved.value == "old");
print 42;
''', " value")
    assert_finished(result)


def test_list_capacity_limit_preserves_contents(tmp_path):
    result = run_stream(tmp_path, '''
import "std:collections" as c;
let xs = c.list_int_new();
let i = 0;
while (i < 1048576) {
    assert(c.list_int_push(xs, i));
    i += 1;
}
assert(!c.list_int_push(xs, -1));
assert(c.list_int_len(xs) == 1048576);
let last = c.list_int_pop(xs);
assert(last.found && last.value == 1048575);
assert(c.list_int_push(xs, -1));
let replaced = c.list_int_get(xs, 1048575);
assert(replaced.found && replaced.value == -1);
print 42;
''')
    assert_finished(result)
