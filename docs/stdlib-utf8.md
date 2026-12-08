# UTF-8: `std:utf8`

[Русский](ru/stdlib-utf8.md)

`string` remains a byte slice: `len`, indexing, `substr` and `char_at`
still use byte offsets and can produce invalid UTF-8. Import `std:utf8`
when a program needs Unicode scalar values rather than bytes.

```aev
import "std:utf8";

let text = "é🌍";
let v = utf8_validate(text);
print v.ok, v.offset, v.count; // true 6 2
let globe = utf8_decode_at(text, 2);
print globe.status, globe.scalar, globe.width; // 0 127757 4
```

- `utf8_validate(text)` scans once, without allocation. It returns
  `Utf8Validation {ok, offset, count}`. On success, `offset` is the byte
  length and `count` is the number of Unicode scalar values. On failure,
  `offset` is where the first malformed sequence starts, and `count`
  counts only the valid prefix. Empty input succeeds with offset and count 0.
- `utf8_decode_at(text, offset)` reads at most four bytes. Offset is a
  zero-based byte position. Its `Utf8Scalar` result has `status`, `scalar`
  (the numeric code point) and `width` (bytes consumed).

| Status | Meaning |
| --- | --- |
| 0 | A valid scalar; consume `width` bytes |
| 1 | Offset is exactly the byte length |
| 2 | Malformed sequence, truncated sequence or a continuation byte at the offset |
| 3 | Offset is negative or greater than the byte length |

Nonzero statuses have `scalar = 0` and `width = 0`. Valid U+0000 has status
0 and width 1. Overlong encodings, surrogates and values above U+10FFFF
are rejected rather than replaced. A single decode does not validate any
earlier bytes. Scalar counts are not grapheme counts: combining marks, CR,
LF and the parts of joined emoji all count individually. The module does
not perform normalization, case mapping or text segmentation.

## Encode a scalar

`utf8_encode(scalar)` takes an `int` and returns
`Utf8Encoding {ok, text}`. Valid Unicode scalar values produce the
shortest one- to four-byte encoding; for example `utf8_encode(127757)`
returns `{true, "🌍"}`. U+0000 is valid and produces a string containing
one zero byte. Negative values, surrogates U+D800–U+DFFF, and values above
U+10FFFF produce `{false, ""}`. The encoder does not replace invalid
values with U+FFFD. Encoded text uses the current arena like other
dynamically constructed strings.
