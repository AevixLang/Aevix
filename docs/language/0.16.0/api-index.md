# Standard library signatures in 0.16.0

[Back to the reference](README.md) · [Library contracts and builtins](stdlib.md)

Source tree: `086b248298b96fa16df260b1747ffbd7586668cc`.

This index records the module's non-underscore source declarations.
It does not grant foreign ABI or layout guarantees. Leading-underscore
helpers are implementation details and are omitted. Builtins do not
belong to any of these modules; see the library contract chapter for them.

## `std:args`

[Module source](../../../stdlib/args.aev)

Declared types: `CliArguments`, `CliSchema`, `CliBuffers`.

```aev
func parse_args(names: string[], takes_value: bool[]) : CliArguments
```

## `std:async_io`

[Module source](../../../stdlib/async_io.aev)

Declared types: `FifoChunk`.

```aev
func open_fifo(path: string): int
func wait_fifo(handle: int, timeout_ms: int): int
func read_fifo(handle: int, limit: int): FifoChunk
func close_fifo(handle: int): bool
func close_fifo_on_exit(handle: int)
```

## `std:collections`

[Module source](../../../stdlib/collections.aev)

Declared types: `MapIntInt`, `MapStrInt`, `MapStrIntEntry`, `SetInt`, `SetStr`, `ListInt`, `ListIntEntry`, `ListStr`, `ListStrEntry`, `List<T>`, `StringMap<T>`, `OrderedSet<T>`.

```aev
func index_of_int(arr: int[], value: int) : int
func contains_int(arr: int[], value: int) : bool
func min_int(arr: int[]) : int
func max_int(arr: int[]) : int
func sort_int(arr: int[])
func reverse_int(arr: int[])
func sum_int(arr: int[]) : int
func map_int_int_new() : MapIntInt
func map_int_int_put(m: ref MapIntInt, key: int, val: int)
func map_int_int_set(m: ref MapIntInt, key: int, val: int)
func map_int_int_add(m: ref MapIntInt, key: int, val: int)
func map_int_int_insert(m: ref MapIntInt, key: int, val: int)
func map_int_int_get(m: MapIntInt, key: int) : int
func map_int_int_lookup(m: MapIntInt, key: int) : int
func map_int_int_find(m: MapIntInt, key: int) : int
func map_int_int_has(m: MapIntInt, key: int) : bool
func map_int_int_contains(m: MapIntInt, key: int) : bool
func map_int_int_contains_key(m: MapIntInt, key: int) : bool
func map_int_int_remove(m: ref MapIntInt, key: int)
func map_int_int_delete(m: ref MapIntInt, key: int)
func map_int_int_del(m: ref MapIntInt, key: int)
func map_int_int_erase(m: ref MapIntInt, key: int)
func map_int_int_clear(m: ref MapIntInt)
func map_int_int_size(m: MapIntInt) : int
func map_int_int_len(m: MapIntInt) : int
func map_int_int_count(m: MapIntInt) : int
func map_int_int_length(m: MapIntInt) : int
func map_int_int_keys(m: MapIntInt) : int[]
func map_int_int_values(m: MapIntInt) : int[]
func map_new_int_int() : MapIntInt
func new_map_int_int() : MapIntInt
func create_map_int_int() : MapIntInt
func map_str_int_new() : MapStrInt
func map_str_int_put(m: ref MapStrInt, key: string, val: int)
func map_str_int_set(m: ref MapStrInt, key: string, val: int)
func map_str_int_add(m: ref MapStrInt, key: string, val: int)
func map_str_int_insert(m: ref MapStrInt, key: string, val: int)
func map_str_int_find_entry(m: MapStrInt, key: string) : MapStrIntEntry
func map_str_int_get(m: MapStrInt, key: string) : int
func map_str_int_lookup(m: MapStrInt, key: string) : int
func map_str_int_find(m: MapStrInt, key: string) : int
func map_str_int_has(m: MapStrInt, key: string) : bool
func map_str_int_contains(m: MapStrInt, key: string) : bool
func map_str_int_contains_key(m: MapStrInt, key: string) : bool
func map_str_int_remove(m: ref MapStrInt, key: string)
func map_str_int_delete(m: ref MapStrInt, key: string)
func map_str_int_del(m: ref MapStrInt, key: string)
func map_str_int_erase(m: ref MapStrInt, key: string)
func map_str_int_clear(m: ref MapStrInt)
func map_str_int_size(m: MapStrInt) : int
func map_str_int_len(m: MapStrInt) : int
func map_str_int_count(m: MapStrInt) : int
func map_str_int_length(m: MapStrInt) : int
func map_str_int_keys(m: MapStrInt) : string[]
func map_str_int_values(m: MapStrInt) : int[]
func map_new_str_int() : MapStrInt
func new_map_str_int() : MapStrInt
func create_map_str_int() : MapStrInt
func set_int_new() : SetInt
func set_int_add(s: ref SetInt, value: int)
func set_int_insert(s: ref SetInt, value: int)
func set_int_contains(s: SetInt, value: int) : bool
func set_int_has(s: SetInt, value: int) : bool
func set_int_remove(s: ref SetInt, value: int)
func set_int_delete(s: ref SetInt, value: int)
func set_int_erase(s: ref SetInt, value: int)
func set_int_clear(s: ref SetInt)
func set_int_size(s: SetInt) : int
func set_int_len(s: SetInt) : int
func set_int_count(s: SetInt) : int
func set_int_length(s: SetInt) : int
func set_int_items(s: SetInt) : int[]
func set_int_to_array(s: SetInt) : int[]
func set_new_int() : SetInt
func new_set_int() : SetInt
func create_set_int() : SetInt
func set_str_new() : SetStr
func set_str_add(s: ref SetStr, value: string)
func set_str_insert(s: ref SetStr, value: string)
func set_str_contains(s: SetStr, value: string) : bool
func set_str_has(s: SetStr, value: string) : bool
func set_str_remove(s: ref SetStr, value: string)
func set_str_delete(s: ref SetStr, value: string)
func set_str_erase(s: ref SetStr, value: string)
func set_str_clear(s: ref SetStr)
func set_str_size(s: SetStr) : int
func set_str_len(s: SetStr) : int
func set_str_count(s: SetStr) : int
func set_str_length(s: SetStr) : int
func set_str_items(s: SetStr) : string[]
func set_str_to_array(s: SetStr) : string[]
func set_new_str() : SetStr
func new_set_str() : SetStr
func create_set_str() : SetStr
func list_int_new() : ListInt
func list_int_len(xs: ListInt) : int
func list_int_get(xs: ListInt, index: int) : ListIntEntry
func list_int_set(xs: ref ListInt, index: int, value: int) : bool
func list_int_push(xs: ref ListInt, value: int) : bool
func list_int_pop(xs: ref ListInt) : ListIntEntry
func list_int_clear(xs: ref ListInt) : bool
func list_int_sort(xs: ref ListInt) : bool
func list_str_new() : ListStr
func list_str_len(xs: ListStr) : int
func list_str_get(xs: ListStr, index: int) : ListStrEntry
func list_str_set(xs: ref ListStr, index: int, value: string) : bool
func list_str_push(xs: ref ListStr, value: string) : bool
func list_str_pop(xs: ref ListStr) : ListStrEntry
func list_str_clear(xs: ref ListStr) : bool
func list_str_sort(xs: ref ListStr) : bool
func new_list<T>(): List<T>
func list_len<T>(xs: List<T>): int
func list_get<T>(xs: List<T>, index: int): Option<T>
func list_set<T>(xs: ref List<T>, index: int, value: T): bool
func list_push<T>(xs: ref List<T>, value: T): bool
func list_pop<T>(xs: ref List<T>): Option<T>
func list_clear<T>(xs: ref List<T>): bool
func new_string_map<T>(): StringMap<T>
func string_map_len<T>(map: StringMap<T>): int
func string_map_get<T>(map: StringMap<T>, key: string): Option<T>
func string_map_set<T>(map: ref StringMap<T>, key: string, value: T): bool
func string_map_remove<T>(map: ref StringMap<T>, key: string): Option<T>
func string_map_clear<T>(map: ref StringMap<T>): bool
func new_ordered_set<T>(): OrderedSet<T>
func ordered_set_len<T>(set: OrderedSet<T>): int
func ordered_set_at<T>(set: OrderedSet<T>, index: int): Option<T>
func ordered_set_has<T>(set: OrderedSet<T>, value: T): bool
func ordered_set_insert<T>(set: ref OrderedSet<T>, value: T): bool
func ordered_set_remove<T>(set: ref OrderedSet<T>, value: T): bool
func ordered_set_clear<T>(set: ref OrderedSet<T>): bool
```

## `std:io`

[Module source](../../../stdlib/io.aev)

Declared types: `FsOpenResult`, `FsReadResult`, `FsKind`, `FsOperation`, `FsError`, `ReadOutcome`.

```aev
func read_file(path: string) : string
func write_file(path: string, data: string) : bool
func read_line() : string
func read_all() : string
func print_line(args: string[])
func print_lines(lines: string[])
func open_input(path: string) : FsOpenResult
func open_directory(path: string, max_entries: int) : FsOpenResult
func read_file_bounded(path: string, max_bytes: int): FsReadResult
func read_stdin_bounded(max_bytes: int): FsReadResult
func open_input_result(path: string): Result<int,FsError>
func open_directory_result(path: string, max_entries: int): Result<int,FsError>
func read_file_result(path: string, max_bytes: int): Result<string,FsError>
func read_chunk_result(handle: int, max_bytes: int): ReadOutcome
func read_line_result(handle: int, max_bytes: int): ReadOutcome
func next_entry_result(handle: int): ReadOutcome
func replace_file_result(path: string, bytes: string): Result<bool,FsError>
```

## `std:json`

[Module source](../../../stdlib/json.aev)

Declared types: `JsonValidation`, `JsonSpan`, `JsonStringResult`, `JsonI64Result`, `JsonBoolResult`, `JsonCodepoint`.

```aev
func json_valid_at(offset: int): JsonValidation
func json_invalid_at(offset: int, code: int): JsonValidation
func json_space(text: string, start: int): int
func json_digit(b: int): bool
func json_hex(b: int): bool
func json_utf8_width(text: string, i: int, lead: int): int
func json_string(text: string, open: int): JsonValidation
func json_number(text: string, start: int): JsonValidation
func json_literal(text: string, start: int, expected: string): JsonValidation
func json_array(text: string, open: int, depth: int): JsonValidation
func json_object(text: string, open: int, depth: int): JsonValidation
func json_value(text: string, start: int, depth: int): JsonValidation
func json_validate(text: string): JsonValidation
func json_validate_object(text: string): JsonValidation
func json_span_error(code: int, offset: int): JsonSpan
func json_kind(byte: int): int
func json_span(text: string, start: int, depth: int): JsonSpan
func json_parse(text: string): JsonSpan
func json_check_span(text: string, span: JsonSpan, kind: int): int
func json_hex_value(byte: int): int
func json_hex_unit(text: string, start: int, end: int): int
func json_escape_scalar(text: string, slash: int, end: int): JsonCodepoint
func json_as_string(text: string, span: JsonSpan): JsonStringResult
func json_key_match(text: string, span: JsonSpan, key: string): int
func json_field(text: string, object: JsonSpan, key: string): JsonSpan
func json_index(text: string, array: JsonSpan, index: int): JsonSpan
func json_as_i64(text: string, span: JsonSpan): JsonI64Result
func json_as_bool(text: string, span: JsonSpan): JsonBoolResult
func json_i64(value: i64): string
func json_bool(value: bool): string
func json_quote(value: string): JsonStringResult
```

## `std:`

[Module source](../../../stdlib/lib.aev)

Convenience imports:

```aev
import "std:text";
import "std:io";
import "std:math";
import "std:collections";
```

## `std:math`

[Module source](../../../stdlib/math.aev)

Declared types: `CheckedI64`.

```aev
func clamp(x: int, lo: int, hi: int) : int
func pow_int(base: int, exp: int) : int
func fact(n: int) : int
func gcd(a: int, b: int) : int
func lcm(a: int, b: int) : int
func is_even(n: int) : bool
func is_odd(n: int) : bool
func pi() : float
func e() : float
func checked_add_i64(lhs: i64, rhs: i64) : CheckedI64
func checked_mul_i64(lhs: i64, rhs: i64) : CheckedI64
```

## `std:path`

[Module source](../../../stdlib/path.aev)

```aev
func path_join(base: string, right: string) : string
func path_is_absolute(path: string): bool
func path_basename(path: string): string
func path_parent(path: string): string
```

## `std:task`

[Module source](../../../stdlib/task.aev)

```aev
func open(workers: int, capacity: int): int
func cancel(pool: int, job: int): int
func take_i64(pool: int, job: int, result: ref i64): int
func close(pool: int): bool
func close_on_exit(pool: int)
```

## `std:terminal`

[Module source](../../../stdlib/terminal.aev)

Declared types: `Viewport`.

```aev
func is_output_tty(): bool
func size(): Viewport
func move_to(row: int, column: int): bool
func clear_screen(): bool
func hide_cursor(): bool
func show_cursor(): bool
func reset_style(): bool
func foreground_rgb(r: int, g: int, b: int): bool
func background_rgb(r: int, g: int, b: int): bool
func open_keys(): int
func read_key(handle: int, timeout_ms: int): int
func close_keys(handle: int): bool
```

## `std:text`

[Module source](../../../stdlib/text.aev)

```aev
func is_empty(s: string) : bool
func repeat(s: string, n: int) : string
func pad_left(s: string, width: int, fill: string) : string
func pad_right(s: string, width: int, fill: string) : string
func index_of(s: string, needle: string) : int
func last_index_of(s: string, needle: string) : int
func count(s: string, needle: string) : int
func strip_prefix(s: string, prefix: string) : string
func strip_suffix(s: string, suffix: string) : string
func equals_ignore_case(a: string, b: string) : bool
```

## `std:time`

[Module source](../../../stdlib/time.aev)

```aev
func monotonic_ns(): i64
func elapsed_ns(start: i64, finish: i64): i64
func sleep_ns(duration: i64): int
func sleep_ms(duration: int): int
```

## `std:utf8`

[Module source](../../../stdlib/utf8.aev)

Declared types: `Utf8Scalar`, `Utf8Validation`, `Utf8Encoding`.

```aev
func utf8_decode_at(text: string, offset: int): Utf8Scalar
func utf8_validate(text: string): Utf8Validation
func utf8_encode(scalar: int): Utf8Encoding
```

Indexed 233 function declarations in 13 module files.
