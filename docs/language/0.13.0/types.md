# Types and values

**English** · [Русский](types.ru.md)

This chapter describes **Aevix 0.13.0**, not current development. See the [tagged syntax chapter](https://github.com/AevixLang/Aevix/blob/v0.13.0/Syntax.md#1-type-system), [explicit conversion contract](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/fixed-width-conversions.md), and [storage and lifetime](storage.md).

## Scalar types

| Type | Meaning and range |
| --- | --- |
| `bool` | `false` or `true`. Comparison and logical operators produce booleans. |
| `i8` | Signed 8-bit, −128 to 127. |
| `i16` | Signed 16-bit, −32,768 to 32,767. |
| `i32` / `int` | Signed 32-bit, −2,147,483,648 to 2,147,483,647. |
| `i64` | Signed 64-bit, −9,223,372,036,854,775,808 to 9,223,372,036,854,775,807. |
| `u8` | Unsigned 8-bit, 0 to 255. |
| `u16` | Unsigned 16-bit, 0 to 65,535. |
| `u32` | Unsigned 32-bit, 0 to 4,294,967,295. |
| `u64` | Unsigned 64-bit, 0 to 18,446,744,073,709,551,615. |
| `f32` | IEEE binary32: 24 bits of significand precision; largest finite magnitude ≈3.40×10³⁸. |
| `f64` / `float` | IEEE binary64: 53 bits of significand precision; largest finite magnitude ≈1.80×10³⁰⁸. |
| `string` | A byte slice. May contain UTF-8, NUL or malformed UTF-8. |
| `void` | Function result indicating no value; omitted function result defaults to this. |

`let x = 10;` infers `int`; `let x = 10.0;` infers `float`.
Write a typed declaration to select another width: `let n: u64 = 70;`.
Type names that are spelling aliases do not change numeric width, representation or reference compatibility.

## Arithmetic and conversions

- Numeric literals in an explicitly typed context must fit their integer type. Do not rely on an implicit narrowing conversion for a computed value. Use explicit conversions when a width or signedness is part of the interface. An integer can be promoted to floating point, but that conversion can lose precision.
- Use `+`, `-`, `*`, `/`, and `%`; `%` is remainder, not always-positive mathematical modulo. Signed division truncates toward zero: `-7 / 3` is `-2` and `-7 % 3` is `-1`. Integer division/remainder reject a zero divisor and the signed minimum divided by −1 after coercion, with stderr diagnostic and exit 1. This is not a promise of checked arithmetic for every operator. Use `std:math` checked i64 helpers to detect overflow on addition and multiplication.
- **Wide literals in i32 arithmetic.** When an arithmetic expression with an explicitly typed `int`/`i32` operand selects i32 for `+`, `-`, `*`, `/` or `%`, the other operand can be a wider integer literal. In that context the accepted literal is reduced to its low 32 bits and interpreted as signed. For example, with `let x: int = 3;`, `x + 4294967295` is `2`. A divisor of `4294967296` reduces to zero and traps. This is not a general literal conversion: an out-of-range standalone `int` literal, bare initializer literal, comparison operand or argument to an `int` parameter does not get this wrapping treatment. Use a fitting value or an explicitly wider type where needed. These are Aevix language/LLVM results, not a claim that Forge accepts the same expressions.
- Floating division is not subject to the integer zero-divisor rule. IEEE values include infinities, NaNs, signed zeros and subnormals. Do not use integer checks to infer floating behavior, or assume floating equality is approximate.
- Integer comparisons require compatible types. Accepted mixed-width integer comparisons preserve mathematical order (for example comparing a `u64` above the signed 32-bit range with a positive `int` literal). Other combinations, such as a signed `i64` variable against a `u64` variable, can be rejected; align types explicitly rather than assume automatic signed/unsigned promotion.
- Boolean `&&` and `||` short-circuit; an unused operand is not evaluated. Comparisons produce `bool`.
- `to_i8`, `to_i16`, `to_i32`, `to_u16`, `to_u32` and `to_u64` accept numeric input. A statically known out-of-range integer fails to compile. A dynamic out-of-range result prints `numeric conversion out of range` to stderr and exits 1. Float-to-integer conversions truncate first, then check representability; NaN and infinity are invalid. Signed negatives are not reinterpreted as large unsigned values by these checked conversions.
- `to_u8` and `to_i64` are earlier integer conversions; their dynamic bit/narrowing behavior is not the same checked contract. `to_f32` and `to_f64` follow floating rounding/overflow; neither makes all integers exactly representable. `to_int` and `to_float` also parse a leading number from a string; use a reader such as `json_as_i64` for strict JSON numbers instead. See [the tagged conversion tests](https://github.com/AevixLang/Aevix/blob/v0.13.0/frontend/tests/test_fixed_width_conversions.py).

## Byte strings and Unicode

`len("é🌍")` is **6 bytes**, not two characters. `s[i]` checks the zero-based byte index and traps if it is out of bounds. In a numeric expression it returns an `int` by sign-extending the stored 8-bit byte: with `let s = "é"; let n: int = s[0];`, `n` is `-61` (byte `0xC3`). A direct `print s[0];` instead writes that raw byte followed by a newline; it does not print `-61` or the whole scalar `é`. Printing the bound integer `n` prints its decimal value.

`byte_at(s, i)` gives an **unsigned** byte value (195 for that same first byte), or `-1` for an invalid offset, without trapping. `char_at(s, i)` gives a one-byte string or empty outside the range. `substr(s, start, count)` operates in bytes and clamps its range. Splitting a multibyte sequence can yield invalid UTF-8. Bytewise equality does not normalize Unicode.

`string_from_bytes(bytes, count)` copies a prefix of a `u8[]`, including zero bytes. A negative count or a count beyond the slice length returns an empty string. `split` preserves empty parts; an empty separator yields a one-element slice containing the source text. `+` concatenates strings. Literal escapes include newline, tab, carriage return, backslash and double quote. An f-string such as `f"n={n}"` interpolates via concatenation and `to_str`; doubled braces are literal. Use [`std:utf8`](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/stdlib-utf8.md) to decode and validate Unicode scalars, not for grapheme segmentation, case mapping or normalization. See [byte-string tests](https://github.com/AevixLang/Aevix/blob/v0.13.0/frontend/tests/test_v10_byte_strings.py).

## Aggregate types and references

| Form | Example | Value and copying semantics |
| --- | --- | --- |
| Fixed array, `T[N]` | `let data: int[3] = [1, 2, 3];` | Has a fixed element count. Copying it copies its element values. |
| Slice, `T[]` | `let data: int[] = [1, 2, 3];` | Copying the descriptor does not duplicate its backing elements. Element writes through aliases are visible. |
| Runtime allocation | `let data = new int[n];` | A zero-initialized arena-backed slice. Count must be positive, and total element bytes must fit a signed 32-bit count. |
| Struct | `struct Point { x: int, y: int }` | A named record. Positional construction follows declaration order; named construction supplies each field exactly once, in any order. Do not mix styles. |
| Enum | `enum Color { red, green, blue }` | A named finite set. Variant indices start at zero in declaration order. `Color.green` is a value, not assignable storage; printing emits the variant name. |
| Reference parameter | `func set(x: ref int) { x = 7; }` | Borrows writable caller storage with the exact parameter type. It is not a freely storable pointer value. |

Arrays and slices use zero-based indexing and checked out-of-range access; strings do not supply a writable byte lvalue. A struct copy copies each field value, so a slice field in the copy can still share backing elements with the original. `ref` parameters must bind assignable storage of matching shape/signedness/width; neither a temporary nor a widened value qualifies. A call may spell a declared reference argument explicitly as `set(ref n)` or omit the marker as `set(n)`. The marker does not change call semantics and is not accepted on by-value, builtin, native-C, or deferred calls. Avoid aliasing two mutable reference parameters; simple duplicate bindings are rejected, but this is not a general alias-analysis guarantee. See [reference tests](https://github.com/AevixLang/Aevix/blob/v0.13.0/frontend/tests/test_explicit_ref_arguments.py).

This example uses both kinds of storage: the fixed array's copy is independent, but the record holds a slice into the shared buffer.

```aev
struct Bucket { data: int[], name: string }

let fixed: int[3] = [1, 2, 3];
let copy = fixed;
copy[0] = 9;
let shared: int[] = [1, 2, 3];
let bucket = Bucket { name: "items", data: shared };
bucket.data[0] = 9;
print fixed[0], copy[0], shared[0]; // 1 9 9
```
