# JSON validation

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

This module does not validate application schemas or reject duplicate keys.
It checks number and Unicode escape syntax without converting numbers or
decoding escapes. Raw strings must contain valid UTF-8. Escaped unpaired
surrogates are accepted by the syntax validator but may not be interoperable.

For byte-oriented parsing, `byte_at(text, index)` returns a byte in 0–255 or
`-1` for an out-of-range signed `int` index. It does not allocate or decode
a Unicode code point.
