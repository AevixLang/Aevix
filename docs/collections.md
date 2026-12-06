# Arena-backed collections

[Русская версия](ru/collections.md)

Import `std:collections` for monomorphic maps, sets and lists.

## String-key maps

Use `map_str_int_find_entry(map, key)` to distinguish an absent key from
an explicit zero. Its `MapStrIntEntry` result contains `found: bool` and
`value: int`. Absence produces `{false, 0}`. Existing `get`, `lookup` and
`find` calls still return zero on absence.

`map_str_int_keys` and `map_str_int_values` return snapshots in matching
insertion order. Replacing a value keeps its original position. Removing a key
and inserting it again puts it at the end. String keys compare exact bytes.

## Growable lists

Create a list with `list_int_new()` (a signed 32-bit integer) or
`list_str_new()`. Both families support the same operations:

| Operation | Return or effect |
| --- | --- |
| `list_*_len(list)` | Current logical length. |
| `list_*_push(list, value)` | Append; false at the capacity limit or from the wrong epoch. |
| `list_*_get(list, index)` | `found` and `value`; negative or out-of-range indices return not found. |
| `list_*_set(list, index, value)` | Replace a valid element, returning false on failure. |
| `list_*_pop(list)` | Remove the last element, returning not found for an empty list. |
| `list_*_sort(list)` | In-place ascending sort, returning false from the wrong epoch. |
| `list_*_clear(list)` | Reset logical length while retaining capacity. |

Capacity grows by doubling up to 1,048,576 entries, with amortized O(1)
append until that ceiling. The arena still terminates on allocation failure;
false does not represent general out-of-memory recovery. Heapsort uses no
extra arena storage. Equal strings have no stable identity ordering. String order
is lexicographic on unsigned UTF-8 bytes, not locale collation.

Use the constructor and keep one mutable list binding; copying the struct
would also copy a reference to its backing storage, not create an independent
list. Do not write the struct's implementation fields. The list and the string
values it stores must live in its owning epoch or longer. The API only accesses
backing data while the creating epoch is current (including the implicit root).
Mutators from a nested or different epoch fail without writing; `get` and `pop`
report not found there and `len` returns zero. This also prevents an inner-epoch
string from being retained by a list in a parent epoch. String storage is shared
by byte slice, not copied. Growing does not free the old allocation individually;
all list allocations are reclaimed when their owner epoch rolls back.
