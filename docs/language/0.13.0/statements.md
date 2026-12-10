# Statements and declarations

**English** · [Русский](statements.ru.md)

These syntax skeletons describe the native parser in Aevix 0.13.0, followed by constraints imposed during semantic checking or native code generation. See [expressions](expressions.md) for term syntax and [modules](modules.md) for entry files and imports.

## Blocks, bindings, and simple statements

```ebnf
program    = { statement } ;
block      = "{", { statement }, "}" ;
binding    = "let", identifier, [ ":", type ], "=", expr ;
assignment = expr, ( "=" | "+=" | "-=" | "*=" | "/=" ), expr ;
simple     = ( binding | assignment | expr ), ";"
           | "print", [ expr, { ",", expr } ], ";"
           | "return", [ expr ], ";"
           | ( "break" | "continue" ), ";" ;
type       = base-type, [ "[", [ decimal-integer ], "]" ] ;
base-type  = primitive-type | qualified-name ;
```

Blocks occur in functions, structured control flow, and regions; a bare C-style `{ ... }` is not a general block statement. Open blocks introduce scopes. Use a semicolon after simple statements and imports; block forms in the skeletons below have no trailing semicolon. In particular, a lone `;` is not an empty statement.

- `let` always has an initializer. The optional annotation supplies a type; otherwise the compiler infers one. A file-scope binding in the entry module can be read or changed by its functions. An inner declaration may shadow an outer binding. The file-scope executable statements of an imported file, including its `let` statements, do not become globals of the importing file.
- The parser starts assignment with an expression; use writable storage on the left, not a literal or function result. Compound assignment is numeric. `%=` is recognized lexically but not parsed as an assignment. The declared storage type still governs what can be stored.
- `print` is a statement. Arguments are separated by a single space, followed by one newline. `print;` emits a blank line. Unlike ordinary calls, it is not written as `print(...)` with comma-separated expressions *inside* the parentheses.
- A call whose result is unused can be written as an expression statement. Assignment is not an expression and cannot appear as a call argument or initializer.

## Functions, structs, and enums

```ebnf
function     = "func", identifier, "(", [ parameter, { ",", parameter } ], ")",
               [ ":", type ], block ;
parameter    = identifier, [ ":", [ "ref" ], type ] ;
struct       = "struct", identifier, "{", [ field, { ",", field }, [ "," ] ], "}" ;
field        = identifier, ":", type ;
enum         = "enum", identifier, "{", [ identifier, { ",", identifier }, [ "," ] ], "}" ;
```

Put functions, structs, and enums at file scope. The parser can encounter declaration syntax inside bodies, but nested functions are explicitly rejected by sema and only file-scope declarations participate in the module contract. The parser allows an omitted parameter annotation, but do not assume it means `int`: the released checker can reject an ordinary call to an unannotated parameter as a type mismatch. Annotate callable parameters explicitly. A return annotation is optional; omit it for a function with no result. A function with a non-void result must return a compatible value on every reachable path the checker requires. A loop alone does not establish a definite return. Use `return;` to leave a no-result function. These are named functions, not lambdas or overload declarations.

Struct declarations list named, typed fields; enum declarations list names, not explicit numeric discriminants or payloads. Both declaration lists allow a trailing comma. A parameter list does not. A type spelling has at most one array suffix in this parser; `T[N]` uses a decimal number, not a length expression. Reference declaration and call-site rules are detailed in [expressions](expressions.md#function-calls-and-references).

```aev
struct Reading { value: int, }
enum Status { idle, ready, }
let seen = 0;
func record(x: ref Reading) {
    seen += 1;
    x.value += 2;
}
let item = Reading { value: 10, };
record(ref item);
print seen, item.value, Status.ready;
```

## Conditions and loops

```ebnf
if-stmt      = "if", "(", expr, ")", block, [ "else", ( if-stmt | block ) ] ;
while-stmt   = "while", "(", expr, ")", block ;
for-stmt     = "for", "(", [ for-init ], ";", [ expr ], ";", [ for-step ], ")", block
             | "for", identifier, "in", expr, [ "..<", expr ], block ;
for-init     = binding | assignment | expr ;
for-step     = assignment | expr ;
```

- A condition for `if`, `while` and an explicit C-style `for` test must produce a bool in the native program. Parsing the expression does not establish that, and the backend may reject a condition that got through `check`. Use `x != 0` rather than inspecting an integer for truthiness.
- C-style initialization runs once, then the condition is checked before each iteration. Omit the condition for an unconditional loop. The step follows the body; a `continue` also proceeds to the step.
- For-in takes an array or slice, and the loop variable is a value binding, not a reference to the array element. Use indices when writing back to the array.
- A half-open range is `for i in low..<high { ... }`. Its bounds are evaluated once into `int` bindings; it advances upward by one and excludes `high`. It is empty if the lower bound is not below the upper bound. Changing the visible loop variable does not change the hidden counter. There is no inclusive or descending range token in this grammar. In a for-in header, use parentheses around a brace-containing iterable expression when necessary to separate it from the loop body.
- `break;` and `continue;` address the innermost enclosing loop and are errors outside one. There are no labelled variants.

```aev
let values: int[3] = [2, 4, 6];
let total = 0;
for value in values { total += value; }
for i in 0..<3 { values[i] += i; }
for (let i = 0; i < len(values); i += 1) {
    if (i == 1) { continue; }
    print values[i];
}
print total;
```

### Unsigned loop items

In the released LLVM backend, directly printing the maximum `u32` or `u64` from the implicit fixed-array loop binding prints `-1` in the checked example, while looking up the same element by index prints the unsigned decimal. Use an explicit indexed read when preserving the unsigned interpretation is important. This is a release-specific code generation issue, not a change to the array's stored bits.

See [unsigned_loop_items.aev](examples/unsigned_loop_items.aev) for exact output. [Русское пояснение](unsigned-loop-items.ru.md).

## Match statements and regions

```ebnf
match-stmt = "match", "(", expr, ")", "{", { statement-arm, [ "," ] }, "}" ;
statement-arm = "case", expr, ( "=>" | ":" ), block
              | "default", ( "=>" | ":" ), block ;
region = ( "hot" | "epoch" ), block ;
defer-stmt = "defer", direct-call, ";" ;
```

For exit order, argument timing, and examples, see [scoped cleanup](defer.md).

A match statement runs the matching block without fallthrough. Match cases must be type-compatible with the scrutinee. A default is optional for non-enum statements. An enum match without default must cover every variant. Repeated enum cases and duplicate defaults are rejected. The parser also accepts the legacy colon separator for **statement** arms, and optional commas between arms. Prefer `=>` for new source. [Match expressions](expressions.md#match-as-a-value) have different result/default rules and do not accept a colon separator.

`hot` and `epoch` are blocks, not function modifiers. A hot block exposes a region to optimization policy; it does not change the meaning of its statements. Epoch restores arena state when execution leaves it, including exits through `break`, `continue` or `return`. Do not retain a slice, string or arena-linked aggregate allocated in an epoch past that epoch. Scalar values can survive. An epoch inside a hot region is rejected.

`defer` captures evaluated arguments at registration, then runs the call when control leaves the current scope. Calls registered in the same scope execute in reverse registration order. Structured exits run cleanup for exited scopes, not for still-active scopes. This is not a closure or an exception handler. In 0.13.0 the target must be an Aevix function returning no value, with only numeric or bool parameters passed by value, or the builtin `file_close`. Explicit `ref` arguments are disallowed. Do not rely on deferred calls running after a process-termination builtin or a runtime trap.

```aev
func report(value: int) { print value; }
let n = 5;
if (true) {
    defer report(n);
    n = 99;
    defer report(2);
    print n;
}
match (n) {
    case 99 => { print "updated"; },
    default => { print "other"; },
}
```

Output is `99`, `2`, `5`, then `updated`, each on its own line.

Tag implementation: [parser](https://github.com/AevixLang/Aevix/blob/v0.13.0/frontend/cpp/parser.hpp), [semantic checker](https://github.com/AevixLang/Aevix/blob/v0.13.0/backend/sema/sema.cpp), [native lowering](https://github.com/AevixLang/Aevix/blob/v0.13.0/backend/src/codegen.cpp), and [defer regression tests](https://github.com/AevixLang/Aevix/blob/v0.13.0/frontend/tests/test_defer_cleanup.py).
