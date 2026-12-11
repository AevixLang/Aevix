# Generic collections in Aevix 0.16

`std:collections` adds `List<T>` and `StringMap<T>` with explicit type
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
