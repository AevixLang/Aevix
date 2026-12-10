# Expressions

**English** · [Русский](expressions.ru.md)

Expression syntax below follows the parser shipped in Aevix 0.13.0. The parser's acceptance is not a promise that an operation is well typed or implemented by the backend. See [lexical structure](lexical.md) for literal spelling and [statements](statements.md) for assignments and statement-level control flow.

## Grammar and precedence

```ebnf
expr        = or-expr ;
or-expr     = and-expr, { "||", and-expr } ;
and-expr    = comparison, { "&&", comparison } ;
comparison  = sum, { ( "==" | "!=" | "<" | "<=" | ">" | ">=" ), sum } ;
sum         = product, { ( "+" | "-" ), product } ;
product     = unary, { ( "*" | "/" | "%" ), unary } ;
unary       = ( "-" | "!" ), unary | atom ;
atom        = literal | "(", expr, ")" | array-literal | new-array
            | struct-literal | match-expr | identifier, { suffix } ;
suffix      = "(", [ argument, { ",", argument } ], ")"
            | "[", expr, "]" | ".", identifier ;
argument    = [ "ref" ], expr ;
```

Read from top to bottom as loose to tight, with postfix suffixes tightest. Binary repetitions associate to the left; prefix operators recurse to the right. Comparisons are ordinary binary operators, not mathematical chained comparisons: `a < b < c` parses as `(a < b) < c`, which does not compare the three numbers pairwise. Use `a < b && b < c`.

Suffixes attach to an identifier-rooted expression. The 0.13.0 parser returns a parenthesized expression, array literal, new allocation, string literal, and match expression directly; do not assume arbitrary postfix application, such as `(a)[0]` or `[1, 2][0]`. Bind their results to names first. The parser can form broader suffix chains on identifier roots than sema/codegen support. Calls use declared names or dotted module names, not runtime function values.

## Numeric and string expressions

- `-` negates signed integers or floats. `!`, `&&` and `||` require bools. `&&` and `||` short-circuit: the right operand is skipped when the left already determines the result.
- `+ - * / %` apply to compatible numeric types. Use explicit conversions (for example `to_i64` or `to_f64`) where coercion would be ambiguous, narrowing is needed, or signedness differs. Integer division truncates toward zero; integer remainder follows signed or unsigned operand behavior rather than mathematical modulo. The native backend checks division/remainder by zero and the signed minimum divided by `-1`. Do not infer universal integer overflow checks from those division checks.
- `+` also concatenates strings. Other string arithmetic and string relational ordering are not provided by these operators. Use `==`/`!=` for strings and related compatible values. Equality between the same type is sema's broad preliminary rule; it does not promise equality lowering for every aggregate.
- Plain and formatted string literal syntax is described in [lexical structure](lexical.md#strings-and-escapes). Formatting is parse-time desugaring to string pieces and `to_str` calls, not a general format-specifier mini-language.

```aev
let a = 7;
let b = 3;
let ready = a > b && b > 0;
print a / b, a % b, ready;
print "aevix" + " language";
```

The first line prints `2 1 true`.

## Arrays, indexing, fields, and construction

```ebnf
array-literal  = "[", [ expr, { ",", expr } ], "]" ;
new-array      = "new", base-type, "[", expr, "]" ;
struct-literal = qualified-name, "{", [ initializer, { ",", initializer }, [ "," ] ], "}" ;
initializer   = expr | identifier, ":", expr ;
qualified-name = identifier, { ".", identifier } ;
```

`T[N]` in a **type** is a fixed array with a decimal numeral length; `T[]` is an open array (slice). This is separate from `new T[n]`, where the length is an integer expression and the allocation result is a slice. An array literal in a binding or argument is interpreted according to its available type context. Write an explicit element type for an empty literal. A trailing comma is not accepted in an array literal or call argument list.

Indexing requires an integer index and an array, slice, or string. Indices start at zero. String indices refer to **bytes**, not Unicode scalar values; the expression type is `int`. To read Unicode scalars, use the appropriate UTF-8 library API rather than counting string indices as characters. String bytes cannot serve as writable `ref` argument storage. The separate `char_at` builtin returns a byte-sized string, not a Unicode character abstraction.

A struct literal must supply each field once, either positionally in declaration order or entirely using named fields. The parser records both forms, but sema rejects mixing positional and named arguments, unknown or duplicate names, missing fields, and mismatched field types. A trailing comma is accepted in a struct literal. Access fields as `value.field` and enum variants as `Type.Variant`. Fields and enum variants are not automatically interchangeable writable storage.

```aev
struct Point { x: int, y: int }
let p = Point { y: 4, x: 3, };
let a: int[2] = [p.x, p.y];
let b = new int[len(a)];
b[0] = a[1];
print a[0], b[0];
```

## Function calls and references

A call's parameter number and types must match its declaration. In `f(ref value)`, the call-site `ref` is optional when the parameter is declared as `name: ref T`. It may only be supplied to a matching declared Aevix reference parameter; it does not turn a by-value parameter, a builtin or a native C declaration into a reference parameter.

Reference arguments need addressable storage, such as a variable, array element, or struct field, of the exact parameter storage type after canonicalizing aliases. Ordinary numeric widening or conversion is not reference binding. Temporaries, enum variants, and indexed string bytes cannot bind. In a single call, two reference arguments rooted in the same variable are rejected, even when the argument expressions name different elements or fields.

```aev
func add_one(n: ref int) { n += 1; }
let x = 4;
add_one(ref x);
add_one(x);
print x;
```

The result is `6`. `add_one(4);` and `add_one(x + 1);` parse but fail the reference check.

In 0.13.0, use an explicit conversion when supplying an integer literal
to a by-value `i8`, `u8`, `i16` or `u16` parameter, for example
`put(to_u8(255))`. The checker can accept the in-range `put(255)`,
but the released native backend rejects it. A variable of the exact
type also works.

## Match as a value

```ebnf
match-expr = "match", "(", expr, ")", "{", { value-arm, [ "," ] }, "}" ;
value-arm  = "case", expr, "=>", expr | "default", "=>", expr ;
```

Write `=>`, not the legacy colon accepted by the statement form. The result arms are expressions, not blocks. Case expressions must match the scrutinee type; arm results must agree on one type. With a non-enum scrutinee, a default arm is required. With an enum, explicitly cover each variant or supply a default; duplicate default arms and repeated enum variant cases are rejected. Only the result expression in the selected branch is evaluated.

```aev
enum Mode { idle, running }
let m = Mode.running;
let code = match (m) {
    case Mode.idle => 0,
    case Mode.running => 1,
};
let label = match (code) { case 1 => "on", default => "off" };
print label;
```

Tag implementation: [parser](https://github.com/AevixLang/Aevix/blob/v0.13.0/frontend/cpp/parser.hpp), [semantic checker](https://github.com/AevixLang/Aevix/blob/v0.13.0/backend/sema/sema.cpp), [reference call tests](https://github.com/AevixLang/Aevix/blob/v0.13.0/frontend/tests/test_explicit_ref_arguments.py), and [match expression tests](https://github.com/AevixLang/Aevix/blob/v0.13.0/frontend/tests/test_match_expr.py).
