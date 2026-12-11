# Generic collections in Aevix 0.16

`std:collections` adds `List<T>`, `StringMap<T>`, and `OrderedSet<T>` with explicit type
arguments. The type checker specializes the functions for the named type; for
example, `StringMap<int>` cannot be passed to a `StringMap<Player>` function.
The older monomorphic lists, dictionaries and sets remain available.

Both collections belong to the arena epoch that creates their storage.
Operations from another epoch do not touch the collection. Treat the record
fields as implementation details and pass a mutable collection with `ref`;
copying its descriptor is not a deep copy.

## StringMap<T>

`new_string_map<T>()` creates a map whose keys use Aevix string equality.
`string_map_set<T>(ref map, key, value)` inserts or updates a value.
`string_map_get<T>(map, key)` and `string_map_remove<T>(ref map, key)` return
`Option<T>`, so a missing key is distinct from an empty string key or zero
value. `string_map_len<T>(map)` counts mappings, and
`string_map_clear<T>(ref map)` empties the map without reallocating its arrays.

The table uses open addressing and grows from 16 slots up to 1,048,576
slots at a 75 percent load boundary. Updating a present key and removing a key
do not grow the table. Inserting a new key at the capacity limit returns
`false`; mutations in a non-owning epoch also fail. Deletion preserves lookup
chains, including chains that wrap past the end. There is no iteration-order
promise or resistance guarantee for adversarial hash collisions.

## OrderedSet<T>

`new_ordered_set<T>()` creates a sorted set. The operations that compare
members require `T` to support the language's scalar equality and ordering
operators. Examples include fixed-width integers and floats. Sets of arbitrary
records do not get implicit structural comparison. Floating-point NaN is
rejected and signed zeros represent the same member.

`ordered_set_insert<T>(ref set, value)` returns whether the member was added.
`ordered_set_remove<T>(ref set, value)` returns whether one was removed.
`ordered_set_has<T>(set, value)` tests membership. Read the sorted sequence
using `ordered_set_len<T>(set)` and `ordered_set_at<T>(set, index)`. An invalid
index returns `None`. `ordered_set_clear<T>(ref set)` empties the set.

The set uses binary search for membership and keeps elements contiguous.
Insertion and removal can move the suffix, so favor it when ordered traversal
matters. Existing hash sets are available for large unordered workloads. The
set grows to at most 65,536 elements and returns `false` on over-capacity
insertion; it does not allocate per member.
