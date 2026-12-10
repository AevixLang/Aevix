# Standard library and builtin reference map

**English** · [Русский](stdlib.ru.md)

This is the **0.13.0** library. Builtins belong to the compiler/runtime and need no import. Library modules ship with the toolchain; they are not dependencies in `aevix.lock`. Import a specific module, preferably with an alias: `import "std:json" as json;`. Then call `json.json_parse(text)`. Unaliased declarations merge into the importing namespace and can collide with your identifiers. An `AEVIX_STDLIB` override can point to different code, so remove it when verifying the release.

## Module index

| Import | Use it for | Tagged implementation and contracts |
| --- | --- | --- |
| `std:` | Convenience entry point for **text, io, math and collections only**. Import the newer modules explicitly. | [lib.aev](https://github.com/AevixLang/Aevix/blob/v0.13.0/stdlib/lib.aev) |
| `std:args` | Schema-driven long command-line options | [args.aev](https://github.com/AevixLang/Aevix/blob/v0.13.0/stdlib/args.aev), [argument contract](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/cli-arguments.md) |
| `std:collections` | Integer slice utilities, typed maps, sets and lists | [collections.aev](https://github.com/AevixLang/Aevix/blob/v0.13.0/stdlib/collections.aev), [collection contract](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/collections.md) |
| `std:io` | Convenience I/O and typed file/directory opens | [io.aev](https://github.com/AevixLang/Aevix/blob/v0.13.0/stdlib/io.aev), [bounded filesystem contract](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/file-utilities.md) |
| `std:json` | Syntax validation, typed spans, scalar readers/writers | [json.aev](https://github.com/AevixLang/Aevix/blob/v0.13.0/stdlib/json.aev), [JSON contract](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/stdlib-json.md) |
| `std:math` | Higher-level integer math, checked i64 arithmetic and constants | [math.aev](https://github.com/AevixLang/Aevix/blob/v0.13.0/stdlib/math.aev), [checked math contract](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/checked-math.md) |
| `std:path` | Lexical POSIX path joining | [path.aev](https://github.com/AevixLang/Aevix/blob/v0.13.0/stdlib/path.aev), [filesystem contract](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/file-utilities.md) |
| `std:text` | Byte-oriented text helpers with ASCII case comparison | [text.aev](https://github.com/AevixLang/Aevix/blob/v0.13.0/stdlib/text.aev) |
| `std:utf8` | UTF-8 scalar decoding and validation | [utf8.aev](https://github.com/AevixLang/Aevix/blob/v0.13.0/stdlib/utf8.aev), [UTF-8 contract](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/stdlib-utf8.md) |

## Console, arguments, files and paths

- Builtins `argc()` and `arg(i)` exclude the executable name. Indices start at zero; out-of-range returns the empty string. `std:args.parse_args(names, takes_value)` returns `CliArguments` with `code`, `index`, `token`, `positional_count`, `positionals`, `option_values` and `seen`. It accepts at most 64 schema entries and 256 arguments; use only the first `positional_count` slots. Options use separate values; `--` ends option parsing. No short aliases or `--name=value`. Error codes 1–5 mean invalid schema, too many arguments, unknown option, duplicate option and missing value.
- `std:io.read_file(path)`, `write_file(path, data)` and `read_line()` wrap `read`, `write` and `input`. Empty file contents and read failure can both return `""`. This tagged `read_file` uses seek-based input; use streaming builtins for a sequential source. `write_file` truncates and returns success, not an atomic replacement. In **0.13.0**, `read_all()` stops at the first empty line or EOF and appends a newline after each line it reads; it is **not exact-byte stdin**. Use `file_stdin()` and bounded `file_contents` when blank lines and exact bytes matter.
- `std:io.print_line(args)` prints strings space-separated with a newline; `print_lines(lines)` prints one string per line. Builtin `print` is a statement and accepts multiple comma-separated values. For byte-exact output without a newline, use `stdout_put`; for a diagnostic line, `stderr_line`.
- `std:io.open_input(path)` and `open_directory(path, max_entries)` return `FsOpenResult {handle, code}`. Check `code` before using the handle. The low-level set is `file_open`, `file_open_checked`, `file_create`, `file_stdin`, `file_next` (strips LF/CRLF), `file_chunk` (exact bytes, up to 65,536 per call), `file_contents` (exact remainder, a caller-supplied maximum), `file_status`, `file_put` and `file_close`. Check the status as well as result length: a valid blank line is not EOF. For directory handles use `dir_open`, `dir_next`, `dir_status`, `dir_close`; do not rely on enumeration order or assume names are valid UTF-8.
- `file_replace` stages a whole-file replacement. For streamed updates, `file_atomic_open` + `file_put` + `file_atomic_commit` stage data before replacing the destination; `file_close` on a staged handle aborts. These POSIX operations do not promise persistence through power loss. See the [tagged streaming implementation](https://github.com/AevixLang/Aevix/blob/v0.13.0/backend/src/aevix_runtime.c).
- `std:path.path_join(base, right)` returns the other side if either side is empty. Absolute right operands replace the base; otherwise it inserts a slash only when needed. It does not normalize `..`, resolve symlinks, or confine the result to a directory.

See [byte-exact streaming from stdin](binary-streams.md) for a runnable
example with bounded reads, checked statuses and per-chunk cleanup.

## Text and Unicode

| API | Release behavior |
| --- | --- |
| `is_empty(s)` | Checks for zero bytes. |
| `repeat(s, n)` | Repeats `s`; for `n <= 1` this release returns `s` unchanged. |
| `pad_left(s, width, fill)`, `pad_right(s, width, fill)` | Adds whole copies of `fill` to reach a minimum **byte** width, potentially overshooting it. Supply nonempty fill if padding is needed: the tagged implementation cannot progress with an empty fill. |
| `index_of`, `last_index_of` | Zero-based byte offset or −1. Empty needle is at offset 0 for the first search and the byte length for the last. |
| `count(s, needle)` | Counts non-overlapping matches; an empty needle counts as zero. |
| `strip_prefix`, `strip_suffix` | Remove the specified exact byte prefix/suffix only when present. |
| `equals_ignore_case(a, b)` | ASCII case comparison, not Unicode case folding. |
| `utf8_decode_at(text, offset)` | Returns `Utf8Scalar {status, scalar, width}`: valid scalar (0), exact end (1), malformed sequence/continuation (2), or invalid offset (3). Nonzero status sets scalar and width to zero. |
| `utf8_validate(text)` | Returns `Utf8Validation {ok, offset, count}`. Offset is the byte length on success or the start of the first invalid sequence; count is the valid scalar prefix, not graphemes. |

Always-available text builtins include `len`, `substr`, `split`, `join`, `trim`, `upper`, `lower`, `contains`, `startswith`, `endswith`, `replace`, `byte_at`, `char_at`, `string_from_bytes` and `str_hash`. `upper` and `lower` change ASCII only, and `str_hash` is a stable nonnegative byte hash, not a cryptographic digest. `std:utf8` validates/decodes but **does not have an encoder** in this release. See [types and values](types.md#byte-strings-and-unicode).

## Math

`std:math` exports `clamp`, `pow_int`, `fact`, `gcd`, `lcm`, `is_even`, `is_odd`, `pi`, `e`, `checked_add_i64` and `checked_mul_i64`. Give `clamp` ordered bounds. `pow_int` and `fact` reject negative exponent/input respectively; use only values whose arithmetic fits. For the tagged `gcd`/`lcm`, use nonnegative representable inputs, and do not call `lcm(0, 0)` (division by zero). The checked helpers return `CheckedI64 {ok, value}`; on overflow the value is zero and `ok` is false. The helpers do not change ordinary arithmetic.

`min`, `max`, `abs`, `sqrt`, `sin`, `cos`, `tan`, `log`, `exp`, `floor`, `ceil` and real-power `pow` are compiler builtins, not module imports. `rand(max)` returns an integer in the requested positive range but is not a cryptographic RNG. For numeric conversion contracts and type ranges, see [types and values](types.md).

## Collections

| Family | Documented operations and semantics |
| --- | --- |
| Integer slice utility | `index_of_int`, `contains_int`, `min_int`, `max_int`, `sort_int`, `reverse_int`, `sum_int`. Sort/reverse mutate elements; min/max require a nonempty slice. |
| `MapIntInt`, `MapStrInt` | `map_int_int_*`/`map_str_int_*`: `new`, `put`, `get`, `has`, `remove`, `clear`, `size`, `keys`, `values`. Lookup returning zero cannot distinguish an absent entry from stored zero. String maps expose `map_str_int_find_entry` returning `{found, value}`. Key and value snapshots match insertion order; replacing does not move a key, reinsertion does. String keys compare bytes. The source also lists convenience synonyms. |
| `SetInt`, `SetStr` | `set_int_*`/`set_str_*`: `new`, `add`, `contains`, `remove`, `clear`, `size`, `items`; insertion is idempotent. See the tagged source for synonyms. |
| `ListInt`, `ListStr` | `list_int_*`/`list_str_*`: `new`, `len`, `get`, `set`, `push`, `pop`, `clear`, `sort`. A `get`/`pop` entry distinguishes absence from zero or empty text. Capacity grows up to 1,048,576 entries, subject to allocations succeeding. Mutation and access are restricted to the creating epoch. String order uses unsigned bytes; it is not locale order. |

Do not edit implementation fields or treat copied descriptors as independent allocations. See [storage and lifetimes](storage.md).

## JSON

- `json_validate(text)` and `json_validate_object(text)` return `JsonValidation {ok, offset, error}` with zero-based byte offsets. The latter requires a root object. Document limit is 1 MiB and nesting limit is 64. Syntax validation is not schema validation and does not reject duplicate keys.
- `json_parse(text)` yields `JsonSpan {error, start, end, kind}`, with an exclusive end; pass the same unchanged input into `json_field`, `json_index` and typed readers. No node tree is built. `json_field` rejects ambiguous matching keys, including escaped aliases; it does not reject every duplicate in the document.
- `json_as_string`, `json_as_i64`, `json_as_bool` return `{error, value}`. String reading decodes escapes and surrogate pairs; invalid raw UTF-8 or unpaired escaped surrogates are not decoded as replacement characters. The i64 reader accepts signed 64-bit decimal integers, not decimal/exponent notation. Absence and wrong kind have their own codes; consult the [JSON contract](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/stdlib-json.md) for all 0–12 codes and kind values.
- `json_quote(value)` validates input UTF-8 and produces one escaped string token (encoded output up to 1 MiB). `json_i64` and `json_bool` render scalar tokens; use `"null"` for null and compose punctuation explicitly. Other parsing helpers in the implementation are not general document entry points.

Other basic runtime builtins include `assert` and `exit`. See the [tagged syntax builtin tables](https://github.com/AevixLang/Aevix/blob/v0.13.0/Syntax.md#12-standard-io-and-builtins) for introductory usage and [tagged semantic analysis](https://github.com/AevixLang/Aevix/tree/v0.13.0/frontend) for the release's accepted calls.
