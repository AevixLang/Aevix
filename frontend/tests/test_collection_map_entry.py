"""Look up a string key without treating a stored zero as absence."""

from test_file_streams import run_stream


def test_map_entry_lookup_distinguishes_zero_and_preserves_order(tmp_path):
    result = run_stream(tmp_path, '''
import "std:collections" as c;
let values = c.map_str_int_new();
let missing = c.map_str_int_find_entry(values, "absent");
assert(!missing.found && missing.value == 0);
c.map_str_int_put(values, "z", 0);
c.map_str_int_put(values, "", -12);
c.map_str_int_put(values, "a", 19);
let zero = c.map_str_int_find_entry(values, "z");
let empty_key = c.map_str_int_find_entry(values, "");
assert(zero.found && zero.value == 0);
assert(empty_key.found && empty_key.value == -12);
assert(c.map_str_int_get(values, "absent") == 0);
assert(c.map_str_int_find(values, "z") == 0);
assert(c.map_str_int_has(values, "z"));
assert(!c.map_str_int_has(values, "absent"));
c.map_str_int_put(values, "", 42);
c.map_str_int_remove(values, "z");
c.map_str_int_put(values, "z", 10);
let keys = c.map_str_int_keys(values);
let entries = c.map_str_int_values(values);
assert(keys[0] == "" && keys[1] == "a" && keys[2] == "z");
assert(entries[0] == 42 && entries[1] == 19 && entries[2] == 10);
print 42;
''')
    assert result.returncode == 0, (result.stdout, result.stderr)
    assert result.stdout.splitlines()[-1] == "42"
