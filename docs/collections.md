# Arena-backed collections

Import `std:collections` for monomorphic maps, sets and lists.

## String-key maps

Use `map_str_int_find_entry(map, key)` to distinguish an absent key from
an explicit zero. Its `MapStrIntEntry` result contains `found: bool` and
`value: int`. Absence produces `{false, 0}`. Existing `get`, `lookup` and
`find` calls still return zero on absence.

`map_str_int_keys` and `map_str_int_values` return snapshots in matching
insertion order. Replacing a value keeps its original position. Removing a key
and inserting it again puts it at the end. String keys compare exact bytes.
