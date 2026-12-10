# Lexical structure

**English** · [Русский](lexical.ru.md)

This chapter describes the native frontend shipped in Aevix 0.13.0. It distinguishes tokens the lexer recognizes from constructs accepted by the parser and semantic checker. See [expressions](expressions.md), [statements](statements.md), and [modules](modules.md) for the larger syntax.

## Source files, positions, and whitespace

Use a plain-text `.aev` file. UTF-8 text is supported in strings, comments and file names; identifiers are ASCII. Prefer UTF-8 without a byte-order mark: the lexer does not treat the UTF-8 BOM as whitespace.

Outside strings, a space, tab, LF, or CR is whitespace. LF advances the recorded line; CRLF therefore works as a line ending. Newlines do **not** end statements or insert semicolons. In CLI JSON diagnostics, a location uses one-based lines and one-based **UTF-8 byte columns**. Tabs and multi-byte characters are not expanded to display columns.

- `//` introduces a comment through the next LF or end of file.
- `/*` opens a comment ending at the first `*/`. A block comment may span lines, but does not nest. End of file before its terminator is a lexical error.
- The lexer treats comment markers within quoted strings as string contents.

## Identifiers and reserved spellings

```ebnf
identifier = ( ASCII-letter | "_" ), { ASCII-letter | decimal-digit | "_" } ;
decimal-digit = "0" | "1" | "2" | "3" | "4" | "5" | "6" | "7" | "8" | "9" ;
```

An ASCII letter is `A`–`Z` or `a`–`z`. Names are case-sensitive. Compiler-generated range-loop names can contain `$`; user identifiers cannot.

| Role | Reserved tokens |
| --- | --- |
| Declarations and modules | `func`, `let`, `struct`, `enum`, `import`, `as`, `ref` |
| Control and statements | `hot`, `epoch`, `print`, `if`, `else`, `while`, `for`, `in`, `return`, `break`, `continue`, `match`, `case`, `default`, `new` |
| Primitive type spellings | `int`, `float`, `bool`, `string`, `i8`, `i16`, `i32`, `i64`, `u8`, `u16`, `u32`, `u64`, `f32`, `f64` |
| Boolean literals | `true`, `false` |

`defer` is contextual rather than a reserved lexer token. At the start of a statement, when followed by an identifier token, it introduces a deferred call. Elsewhere it can be an identifier; for example, `let defer = 2;` uses the name. The letter `f` remains an identifier unless it immediately precedes the opening quote of a formatted string. Builtins such as `len` and `to_i64` are identifier tokens with compiler-defined call semantics; they are not keywords.

## Numeric literals

```ebnf
decimal-integer = decimal-digit, { decimal-digit } ;
decimal-floating = decimal-integer, ".", decimal-integer ;
```

A decimal integer has no base prefix, underscores, suffix, or embedded sign. Leading zeroes are decimal. A decimal float requires digits on both sides of the dot; neither exponent notation nor forms such as `.5` and `2.` are floating literals in this version. Write a typed binding or an explicit numeric conversion, not a suffix. The minus in `-25` is a separate unary operator; unary plus is not in the expression grammar.

The lexer does not itself assign a language type. The parser stores an integer magnitude as an unsigned 64-bit value and rejects an out-of-range magnitude; semantic analysis may reject a much smaller numeral for the chosen type or its default context. See [expressions](expressions.md#numeric-and-string-expressions) for use of typed values. The lexer distinguishes `1..<5` as an integer, the half-open range token, and another integer.

```aev
let count: i64 = 3000000000;
let rate: f64 = 2.5;
print count, -rate;
```

## Strings and escapes

An ordinary string is enclosed in double quotes, with no special meaning for its braces. The lexer translates `\n`, `\t`, `\r`, `\\` and `\"`. For an unknown escape it preserves the backslash and the following character; `\u0041` and `\x41` do **not** encode `A`. A literal may contain physical newlines; an unclosed quote or a trailing backslash at EOF is malformed. There is no single-quoted character-literal syntax.

An interpolated string starts with the adjacent prefix `f"`. The lexer first decodes ordinary string escapes, then the parser splits decoded text into ordinary pieces and `{expression}` pieces. Each expression is parsed on its own and routed through `to_str`; only types accepted by that operation are portable interpolation operands. In literal text, write `{{` and `}}` to emit one brace. An empty hole or a missing closing brace is a parse error. The parser uses the first following `}`, rather than a nested brace matcher, so do not put brace-delimited subexpressions or a literal `}` inside a hole.

```aev
let n = 5;
print f"quantity {n + 2}, {{literal}}";
print "{n}";
```

The lines printed are `quantity 7, {literal}` and `{n}`.

## Punctuation and operators

The lexer recognizes parentheses, braces, brackets, comma, semicolon, colon and dot. The parser uses dot for member/qualified access, `=>` in match arms, and `..<` between range bounds in `for … in …`. `..<` is not a stand-alone expression operator; `..` and `..=` are not alternate ranges.

| Role | Spellings accepted by the parser |
| --- | --- |
| Arithmetic | `+`, `-`, `*`, `/`, `%` |
| Comparison | `==`, `!=`, `<`, `<=`, `>`, `>=` |
| Logical | `!`, `&&`, `\|\|` |
| Assignment statements | `=`, `+=`, `-=`, `*=`, `/=` |

A single `&` or `|` is not a logical operator. A particular lexer–parser discrepancy in 0.13.0 is `%=`: the lexer can produce its token, but the statement parser never accepts it. Use `x = x % y;` for a simple variable. Assignment is not an expression.

Tag implementation: [lexer.hpp](https://github.com/AevixLang/Aevix/blob/v0.13.0/frontend/cpp/lexer.hpp), [parser.hpp](https://github.com/AevixLang/Aevix/blob/v0.13.0/frontend/cpp/parser.hpp), and [interpolation tests](https://github.com/AevixLang/Aevix/blob/v0.13.0/frontend/tests/test_interpolation.py).
