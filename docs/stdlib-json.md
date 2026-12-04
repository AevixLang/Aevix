# JSON validation and typed values

`std:json` checks JSON syntax without decoding values or building a tree.

```aev
import "std:json" as json;

let result = json.json_validate_object("{\"retry\": 3}");
if (result.ok) {
    print "valid configuration";
} else {
    print result.offset, result.error;
}
```

- `json_validate(text)` accepts any JSON value at the root.
- `json_validate_object(text)` additionally requires the root to be an object.
- Both return `JsonValidation`: `ok`, `offset` (zero-based byte offset), and `error`.
  On success the offset is the input length, including trailing whitespace.
- Limits: 1 MiB per document and 64 nested objects or arrays. The size limit
  applies to the string passed to the validator, not to how it was read.

| Code | Meaning |
| ---: | --- |
| 0 | Success |
| 1 | Unexpected token or end of input |
| 2 | Invalid string, escape, unescaped control byte, or raw UTF-8 |
| 3 | Invalid number syntax |
| 4 | Extra data after the root value |
| 5 | Nesting limit reached |
| 6 | Input size limit exceeded |
| 7 | Valid JSON that is not an object (object validator only) |

The syntax validator does not validate application schemas or reject duplicate keys.
It checks number and Unicode escape syntax without converting numbers or
decoding escapes. Raw strings must contain valid UTF-8. Escaped unpaired
surrogates are accepted by the syntax validator but may not be interoperable.

For byte-oriented parsing, `byte_at(text, index)` returns a byte in 0–255 or
`-1` for an out-of-range signed `int` index. It does not allocate or decode
a Unicode code point.

## Typed values

`json_parse(text)` validates the complete document and returns a `JsonSpan`:
`error`, zero-based byte `start`, exclusive `end`, and `kind`. Spans are
offsets, not owned values; pass the same unchanged text to each accessor.
The parser allocates no node tree. Size and depth limits are the same as
the syntax validator, and the input byte limit bounds the token count.

| Kind | Value |
| ---: | --- |
| 1 | Object |
| 2 | Array |
| 3 | String |
| 4 | Number |
| 5 | Boolean |
| 6 | Null |

- `json_field(text, object, key)` looks up a decoded UTF-8 key. Duplicate
  matches are rejected, including escaped aliases of the requested key.
  It does not reject duplicates of other keys or validate an application schema.
- `json_index(text, array, index)` uses a zero-based index. Both lookups
  scan the container without retaining a tree; repeated array indexing is
  suitable for small configuration arrays, not a streaming array iterator.
- `json_as_string`, `json_as_i64`, and `json_as_bool` each return
  `{error, value}`. Strings decode escapes and Unicode surrogate pairs;
  unpaired surrogates rejected here may pass the syntax-only validator.
  The result can contain embedded zero bytes and belongs to the active epoch.
  Integers allow exactly signed 64-bit decimal integers, including both
  endpoints. A decimal point or exponent returns error 10, even when its
  mathematical value is integral.
- `json_quote(value)` returns `{error, value}` with a complete JSON string
  token, escaping control bytes, quotation marks, and backslashes. It
  rejects invalid UTF-8 and limits the encoded result to 1 MiB.
  `json_i64(value)` and `json_bool(value)` produce scalar tokens; use the
  literal `"null"` for null. Compose object/array punctuation explicitly.

| Code | Meaning |
| ---: | --- |
| 8 | Field or index is absent |
| 9 | Value has the wrong kind |
| 10 | Out-of-range integer, non-integer notation, or invalid span bounds |
| 11 | String cannot be decoded or encoded as valid UTF-8 |
| 12 | More than one key matches the lookup |

```aev
import "std:json" as json;

let text = "{\"retry\":3,\"enabled\":true}";
let root = json.json_parse(text);
let retry_span = json.json_field(text, root, "retry");
let retry = json.json_as_i64(text, retry_span);
if (retry.error == 0) {
    print json.json_i64(retry.value);
}
```

To read a config with a fixed limit from disk, open a handle with
`file_open`, call `file_contents(handle, 1048576)`, and check
`file_status(handle)` and `file_close(handle)` before parsing.
