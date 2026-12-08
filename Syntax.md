# Aevix Language Syntax

This document provides the complete specification for the Aevix language (v0.5.0).

## ⚡ Quick Start
```aev
func calculate_sum(limit: int) : int {
    let total = 0;
    for (let i = 0; i < limit; i += 1) {
        total += i;
    }
    return total;
}

let result = calculate_sum(100);
print result;
```

---

## 1. Type System
Aevix is a statically typed language. Types can be declared explicitly or inferred.

| Type | Description | LLVM Mapping |
| :--- | :--- | :--- |
| `int` | 32-bit signed integer | `i32` |
| `float` | Double-precision float (alias for `f64`) | `double` |
| `bool` | Boolean (`true` / `false`) | `i1` |
| `string` | UTF-8 string slice (`{ i8*, i32 }`) | `{ i8*, i32 }` |
| `i8`, `i16`, `i32`, `i64` | Signed fixed-width integers | `i8`, `i16`, `i32`, `i64` |
| `u8`, `u16`, `u32`, `u64` | Unsigned fixed-width integers | `i8`, `i16`, `i32`, `i64` |
| `f32` | 32-bit float | `float` |
| `f64` | 64-bit float | `double` |

Fixed-width types are auto-promoted to `int`/`float` in arithmetic. Assigning a wider type to a narrower target is a compile error unless the value fits.

---

## 2. Variables and Assignments

### Declarations
Use the `let` keyword. Type inference is supported.
```aev
let x: int = 10;      // Explicit
let y = 20.5;         // Inferred as float
let active = true;    // Inferred as bool
```

### Updates
Existing variables are updated via simple assignment:
```aev
x = 15;
```

Compound assignment is supported for the arithmetic operators on numeric
targets (variables, array elements, struct fields):
```aev
x += 5;      // x = x + 5
x -= 3;      // x = x - 3
x *= 4;      // x = x * 4
x /= 2;      // x = x / 2
```
An `int` value is auto-promoted to `float` when the target is `float`
(`f += 2`); assigning a `float` into an `int` target is an error. Compound
assignment on strings, booleans or open arrays (slices) is rejected.

---

## 3. Expressions

### Operators
| Category | Operators | Description |
| :--- | :--- | :--- |
| **Arithmetic** | `+`, `-`, `*`, `/`, `%` | Basic math; `%` is remainder (int or float) |
| **Comparison** | `==`, `!=`, `<`, `>`, `<=`, `>=` | Boolean results |
| **Logic** | `&&`, `||`, `!` | Boolean algebra |
| **Unary** | `-`, `!` | Negation / Inversion |

### Operator Precedence
Ordered from highest to lowest priority:
1. `()` Parentheses
2. `!`, `-` Unary operators
3. `*`, `/`, `%` Multiplication, Division and Remainder
4. `+`, `-` Addition and Subtraction
5. `==`, `!=`, `<`, `>`, `<=`, `>=` Comparisons
6. `&&` Logical AND
7. `||` Logical OR

---

## 4. Control Flow

### Conditional (`if`)
```aev
if (condition) {
    // then block
} else {
    // else block (optional)
}
```

### Pattern match (`match`)
```aev
match (expr) {
    case value => { /* body */ },
    case value => { /* body */ },
    default => { /* body */ }
}
```

The statement compares the scrutinee by equality and runs the first
matching branch. Each body is a block. Commas after branches, including the
last branch, are optional. The legacy `:` delimiter is also accepted.
Case values may be literals, variables, or qualified enum variants such as
`Color.red`. Use at most one `default`. An enum match without `default`
must cover every variant. For other types, a statement without `default`
does nothing if all cases fail.

`match` also has an expression form that yields a value:

```aev
let y = match (x) {
    case 1 => 10,
    case 2 => 20,
    default => 30
};
```

Each arm uses `=>` and yields a single expression; all branches must
have the same type. `default` is required for non-enum scrutinees and
may be omitted when all enum variants are covered.

### Loop (`while`)

```aev
while (condition) {
    // body
}
```

### Iteration (`for`)
C-style loop: `for (init; condition; step) { body }`
```aev
for (let i = 0; i < 10; i += 1) {
    print i;
}
```
Any clause may be omitted (`for (;;)`, `for (; i < 5; i += 1)`, ...) and the
step may use compound assignment.

### Iteration (`for-in`)
Iterate over array elements: `for var in array { body }`
```aev
let nums = [10, 20, 30];
for x in nums {
    print x;
}
```

### Half-open ranges

`for i in start..<end { body }` iterates upwards from `start` up to but
excluding `end`. The two expressions are evaluated once, left to right, before
the first iteration, using the same conversions as an `int` initializer.
If `start >= end`, the body runs zero times.

The loop body gets a fresh `int` variable each iteration. It is visible only in
that body. Assigning to it leaves the internal counter unchanged.
`continue` advances the counter and `break` exits the loop.

```aev
for i in -2..<1 {
    print i; // -2, -1, 0
}
```

The operator `..<` is part of the range loop header. It separates two full
bound expressions and can be surrounded by spaces. Bare `..` and `..=` are
not supported. For an inclusive end, use a C-style loop with an explicit
condition such as `i <= end`.

### `break` / `continue`
`break` exits the innermost loop; `continue` jumps to the next iteration
(the step for a `for` loop, the condition for `while`/`for-in`). Both are only
valid inside a loop — anywhere else is a compile error.
```aev
for (let i = 0; i < 10; i += 1) {
    if (i == 3) { continue; }     // skip 3
    if (i == 6) { break; }        // stop at 6
    print i;
}
```

---

### Scoped cleanup with defer

    let handle = file_open("records.tsv");
    if (handle == 0) { exit(2); }
    defer file_close(handle);

Defer evaluates and copies the call arguments immediately, once and from left
to right. It calls the target when the surrounding block ends. Multiple
registrations run in reverse order. A skipped branch does not register anything;
each loop iteration runs its own registrations. Return values are calculated
before cleanup. Return, break, and continue clean up all scopes they leave,
but not scopes they keep. Cleanup in an epoch runs before that epoch rolls back.

Only a direct call to a declared void function with by-value numeric or bool
parameters, or to file_close (ignoring its bool result), is supported. A module
alias is allowed. The word defer is contextual: an ordinary call named defer
still works. If close errors matter, close explicitly instead. Process exit,
runtime traps and asynchronous termination do not execute lexical cleanup.

## 5. Functions
Functions are defined using the `func` keyword. The return type is optional (defaults to `void`).
Nested `func` declarations are **permanently rejected** — they may appear only at
the top level of a file, and the compiler reports
`function declarations are only allowed at the top level`.

```aev
func power(base: float, exp: float) : float {
    return base * exp;
}
```

### Reference parameters
Prefix a parameter with `ref` to pass it by reference (read-write). The argument must be an lvalue (variable or assignable expression) with the same storage type as the parameter. `int` and `i32` (and `float` and `f64`) are spelling aliases, but numeric widening, changes of signedness, and changes of array shape are not permitted. Temporaries, enum variants, indexed string bytes, and two `ref` params bound to the same variable are compile errors. The parameter declaration determines how the argument is passed. At the call site you may write either `swap(a, b)` or `swap(ref a, ref b)`; an explicit `ref` documents the binding but does not change it. The marker is allowed only for a declared Aevix `ref` parameter, not for by-value parameters, built-in or native C calls, or `defer`.

```aev
func swap(a: ref int, b: ref int) {
    let tmp = a;
    a = b;
    b = tmp;
}

let x = 1;
let y = 2;
swap(x, y);
print x;  // 2
print y;  // 1
```

---

## 6. Modules and imports

A source file can pull declarations (`func` / `struct`) from other files:
```aev
import "utils.aev";            // path relative to the importing file
import "geometry/circle";      // ".aev" is appended when missing
import "submit:io";            // package "submit", module "io" (via aevix.lock)
import "utils.aev" as u;       // namespace the module behind an alias
```

Rules:
- Imports are only allowed at the top level of a file.
- Path-spec resolution order: relative to the importing file → the project's
  `lib/` directory → the directories in `$AEVIX_PATH`.
- A spec with `:` is a package import (`package:module`); the compiler finds
  the package through the project's `aevix.lock` (written by the package
  manager).
- `std:` is the standard library that ships with the toolchain. It bypasses
  `aevix.lock` and resolves against the compiler's `stdlib/` directory (or
  `$AEVIX_STDLIB`). `import "std:"` loads every module; `import "std:text"`
  loads one. See [Standard Library](#14-standard-library).
- Without `as`, imported **declarations** are merged into one flat program.
  Top-level statements of a module (its side effects) are dropped.
- With `as alias`, every exported declaration is scoped behind that alias:
  call it as `alias.fn(...)`, name its types as `alias.Point`, construct them
  as `alias.Point { ... }`, and reach enum variants as `alias.Color.red`.
  Two modules may therefore export the same name under different aliases.
  A module may be imported under more than one alias, and a module imported
  without `as` still merges flat.
- A file imported more than once is included only once (dedup by real path).
- Circular imports are an error.
- A name defined in two different files is a conflict — an error — unless both
  modules are imported under aliases, which keeps them separate.
- `as` and `import` are reserved words (they cannot be used as identifiers).

### Package manager (`aevix-pm`)

The compiler only *reads* the package graph; the `aevix-pm` tool *writes* it.
`aevix-pm` maintains two files at the project root:

- `aevix.toml` — the manifest: your package's name, version, and declared
  dependencies (human-edited intent).
- `aevix.lock` — the resolved, pinned graph (JSON): the exact version and path
  of every dependency. This is what the compiler consumes.

```bash
aevix-pm init myapp                          # scaffold aevix.toml + aevix.lock
aevix-pm add calc --path ../calc             # local working-tree dependency
aevix-pm add remote --git https://host/repo --version "^1.2"
aevix-pm remove calc                         # drop it and re-resolve the lock
aevix-pm list                                # show declared dependencies
aevix-pm install                             # materialize git deps from the lock
aevix-pm update [name]                       # newest tag in the declared range
aevix-pm vendor                              # copy deps into lib/vendor/
aevix-pm tree                                # print the resolved graph
aevix-pm why calc                            # explain why a package is present
```

`aevix-pm add` records the dependency in `aevix.toml` and regenerates
`aevix.lock` deterministically, so diffs stay minimal. A package is a
directory of `.aev` files; `import "calc:"` (empty module) loads its entry
point `lib.aev`, while `import "calc:num"` loads `num.aev` inside it.

Supported dependency sources:

- **`path`** — a local directory, relative to the project root. Useful for
  monorepos; no copy is made.
- **`git`** — a clone URL. `add --git` picks the newest semver tag that
  satisfies `--version` (or an explicit `--rev`), materializes it under
  `lib/<name>/`, and pins the exact commit SHA in `aevix.lock`. `install`
  reproduces that pinned tree on another machine without re-resolving.
  `vendor` copies every dependency into `lib/vendor/<name>/` for a fully
  offline checkout.

- **`registry`** — a directory or HTTP URL. Publish a version with
  `aevix-pm publish --registry <directory-or-url>` and add it to a consumer
  with `aevix-pm add <name> --registry <directory-or-url>`.
  To try HTTP locally, start `aevix-pm serve --root ./registry --addr 127.0.0.1:8080`
  and use `http://127.0.0.1:8080` as the URL. The server accepts uploads without
  authentication, so bind it to loopback for local development.

---

## 7. Arrays and Slices

Fixed-size arrays copy by value; open arrays (`int[]`) are slices `{ data*, len }` allocated in the arena.

```aev
let a: int[3] = [1, 2, 3];       // fixed array, copied by value
print a[1];                      // 2

let b: int[] = [4, 5, 6];        // open array (slice) — copied into the arena
print len(b);                    // 3
b[0] = 9;                        // mutation is visible through the slice
```

`for-in` iterates any array or slice:
```aev
let nums: int[] = [10, 20, 30];
for x in nums { print x; }
```

### `new` — arena allocation

The element count must be positive and the total byte size must fit in a signed 32-bit integer. A statically invalid size is rejected during compilation. An invalid runtime size terminates the program before allocation.

```aev
let n = 5;
let buf = new int[n];            // runtime-sized, zeroed
buf[0] = 42;
let pts = new Point[2];          // array of structs, zeroed
```

Out-of-range array access aborts the program with a bounds error at runtime.

---

## 8. Strings

Strings are byte slices that can contain UTF-8 text. `len(s)`, `s[i]`, `substr` and `char_at` use byte counts or offsets. A byte slice that cuts through a UTF-8 sequence can contain invalid UTF-8.

```aev
let s: string = "hello";
print s;                 // hello  (no quotes)
print len(s);            // 5
print s[0];              // h  (a byte; usable as int: s[0] + 1)
let t = s + " world";    // concatenation (allocated in the arena)
if (s == "hello") { ... }
if (s != "hello") { ... }
```

Strings work as function parameters/returns and struct fields. Arrays of
strings are supported in all the same shapes as `int`: open `string[]` slices,
fixed `string[N]` arrays, `new string[n]`, struct fields and parameters:

```aev
let parts = split("a,b,c", ",");      // -> string[] slice (arena-allocated)
print parts;                          // ["a", "b", "c"]
print parts[1];                       // b
parts[2] = "z";                       // mutable elements
print len(parts);                     // 3
for w in parts { print w; }           // iteration
let words: string[2] = ["x", "y"];    // fixed array
let fresh = new string[2];            // zeroed: ["", ""]
```

`split(s, sep)` splits `s` on every occurrence of `sep` and returns a
`string[]` slice. Empty pieces are preserved (`"a,,b"` by `","` gives
`["a", "", "b"]`); an empty separator returns `[s]` unchanged.

String literals support the escapes `\n`, `\t`, `\r`, `\\` and `\"`; any other
backslash sequence is kept verbatim:

```aev
let msg = "line 1\nline 2\t-tabbed";
```

### Interpolated strings (f-strings)

An `f` immediately before the opening quote marks an interpolated string.
`{expr}` inserts the value of any expression; `{{` and `}}` emit literal
braces. Interpolation desugars to concatenation plus `to_str`, so strings pass
through unchanged and numbers are formatted exactly as `to_str`/`print` do:

```aev
let name = "Aevix";
let n = 3;
print f"hello, {name}! n={n}, n+1={n + 1}";   // hello, Aevix! n=3, n+1=4
print f"{{literal braces}}";                  // {literal braces}
```

A lone `f` is still a normal identifier. Empty `{}` and an unterminated `{`
are parse errors. The native frontend desugars to the
same `+`/`to_str` shape.

`to_int`/`to_float` parse the leading number of a string; `to_str` formats
int/float values back into strings, so numbers and text compose freely:

---

## 9. Structs

```aev
struct Point { x: int, y: int }
struct Bag { items: int[], tag: string }

let p = Point { 1, 2 };                    // positional literal
print p.x + p.y;                           // 3

let q = Point { y: 2, x: 1 };              // named fields, any order
print q;                                   // {1, 2}

let b = Bag { new int[3], "box" };         // open-array fields allowed
b.items[1] = 55;
print b;                                   // {[0, 55, 0], box}

let c = Bag { tag: "bag", items: new int[3] };
```

Struct fields are accessed with `.`; member access chains and arrays of structs work.

Struct literals may be fully positional or fully named — the two styles cannot be
mixed inside one literal. Named fields may appear in any order, but every field
must be given exactly once; there are no defaults. A name that is unknown,
duplicated or left out is a compile error.

---

## 10. Enums

Enums define a set of named integer constants. Variants are assigned indices in declaration order starting from 0.

```aev
enum Color { red, green, blue }
enum Direction { north, south, east, west }

let c = Color.red;
print c;                    // red
print c == Color.green;     // false

if (c == Color.red) {
    print "facing red";
}
```

Enum values are `i32` under the hood. They can be compared, printed (prints the variant name), and used in `if` conditions. Assigning to an enum variant or passing one as a `ref` parameter is a compile error.

---

## 11. Epochs (arena rollback)

`epoch { ... }` saves the arena position on entry and restores it on exit, logically freeing everything allocated inside. Variables defined before the epoch survive, and slices cannot escape an epoch. `break`, `continue` and `return` roll back the epochs they leave. An epoch surrounding the destination remains active. Rollback releases chunks opened inside the epoch and makes the saved chunk available for reuse.

```aev
let keep = new int[2];
epoch {
    let tmp = new int[1000];   // discarded when the epoch exits
}
print len(keep);               // still 2
```

---

## 12. Standard I/O and Builtins

Output is handled by the `print` statement (supports int, float, bool, strings, arrays/slices, structs):
```aev
print "System status: OK";
print 404;
```
`print` accepts multiple comma-separated expressions on one line; values are
space-separated and a single newline is emitted once at the end:
```aev
print 1, "two", 3.5;         // 1 two 3.500000
```
Booleans print as the words `true` / `false` (also inside arrays and structs).
Fixed arrays and open arrays (slices) print in the same bracketed form, for
scalars, strings and structs alike: `[{1, 2}, {3, 4}]`.

Built-in functions:

| Builtin | Signature | Description |
| :--- | :--- | :--- |
| `len(x)` | `len(array or string) -> int` | Length of an array, slice or string |
| `argc()` | `argc() -> int` | Number of CLI arguments (after the program name) |
| `arg(i)` | `arg(i) -> string` | The i-th CLI argument; `""` if out of range |
| `read(fn)` | `read(fn: string) -> string` | Whole file as a string; `""` if unreadable |
| `write(fn, s)` | `write(fn: string, s: string) -> bool` | Write `s` to `fn`, truncating; `true` on success |
| `input()` | `input() -> string` | One line from stdin, without the trailing newline; `""` at EOF |
| `to_int(s)` | `to_int(s: string) -> int` | Leading ASCII decimal prefix, after ASCII space/tab/CR/LF and an optional `-`; `0` if absent or outside signed 32-bit range |
| `to_float(s)` | `to_float(s: string) -> float` | Leading floating-point number of `s`; `0.0` if none |
| `to_str(n)` | `to_str(int or float) -> string` | Number rendered as text (floats use `%f`, matching `print`) |
| `substr(s, start, n)` | `substr(s: string, start: int, n: int) -> string` | Clamped segment of `s`, copied to the arena |
| `split(s, sep)` | `split(s: string, sep: string) -> string[]` | Split `s` on every `sep`; empty pieces preserved |
| `join(arr, sep)` | `join(arr: string[], sep: string) -> string` | Join string array with separator |
| `min(a, b)` | `min(int or float...) -> same` | Smaller of two numbers (int/float/mixed) |
| `max(a, b)` | `max(int or float...) -> same` | Larger of two numbers (int/float/mixed) |
| `abs(n)` | `abs(int or float) -> same` | Absolute value |
| `rand(max)` | `rand(max: int) -> int` | Random integer in `[0, max)` |
| `assert(cond)` | `assert(cond: int or bool)` | If `cond` is 0, print error and `exit(1)` |
| `exit(n)` | `exit(n: int)` | Terminate the program with status `n` |

#### String builtins

| Builtin | Signature | Description |
| :--- | :--- | :--- |
| `trim(s)` | `trim(s: string) -> string` | Strip leading/trailing whitespace |
| `upper(s)` | `upper(s: string) -> string` | Uppercase copy |
| `lower(s)` | `lower(s: string) -> string` | Lowercase copy |
| `contains(h, n)` | `contains(h: string, n: string) -> bool` | `true` if `h` contains `n` |
| `startswith(h, p)` | `startswith(h: string, p: string) -> bool` | `true` if `h` starts with `p` |
| `endswith(h, p)` | `endswith(h: string, p: string) -> bool` | `true` if `h` ends with `p` |
| `replace(s, old, new)` | `replace(s: string, old: string, new: string) -> string` | Replace all `old` with `new` |
| `char_at(s, i)` | `char_at(s: string, i: int) -> string` | One-byte string at offset `i`, or an empty string outside the bounds |
| `str_hash(s)` | `str_hash(s: string) -> int` | Stable non-negative FNV-1a hash; used by `std:collections` |

```aev
hot {
    print argc();
    if (arg(0) == "fail") { exit(7); }
    let name = input();
    write("out.txt", "hello, " + name);
    print read("out.txt");

    let dice = rand(6) + 1;           // random int 1..6
    assert(dice >= 1);                 // abort if false

    let parts = split("a,b,c", ",");  // ["a", "b", "c"]
    let csv = join(parts, ";");       // "a;b;c"

    let s = "  Hello, World!  ";
    print trim(s);                     // "Hello, World!"
    print upper(s);                    // "  HELLO, WORLD!  "
    print contains(s, "World");        // true
    print replace(s, "World", "Aevix"); // "  Hello, Aevix!  "
    print startswith(s, "  H");        // true
    print endswith(s, "!  ");          // true
    print char_at(s, 2);               // "H"
}
```

---

## 13. The `hot` Region
The `hot` block marks a section as a critical hot path. It is a normal block
scope (variables, statements and loops work inside it), and the compiler
applies cache-oriented optimizations to everything it covers:

- the enclosing function gets LLVM's `hot` attribute (aggressive inlining,
  unrolling, vectorization);
- every loop back edge inside the block carries `llvm.loop` metadata enabling
  vectorization (width 4) and unrolling (count 4);
- local slots are 64-byte (cache line) aligned;
- arena allocations made in straight-line code inside the block (concat,
  literals, `new`) are prefetched into L1 before their first use.

Loop bodies deliberately get **no** software prefetch: any call inside a loop
makes LLVM's vectorizer reject that loop, and a vectorized loop streams
through L1 far faster than a prefetch hint could help — sequential access is
already covered by the hardware prefetcher.

The build pipeline runs `opt -O2` between codegen and `llc`, which is what
actually consumes the `hot` attribute and the `llvm.loop` metadata; without
that stage the hints would never reach an optimizer.

`epoch` blocks are rejected inside `hot`. To use both, open the epoch outside
the hot region and put the computation inside `hot`. Optimization hints leave
cache residency and timing hardware-dependent.

```aev
hot {
    let total = 0;
    for (let i = 0; i < len(data); i += 1) {
        total = total + data[i];
    }
    print total;
}
```

---

## 14. Standard Library

The standard library ships with the compiler, is written in Aevix where
possible, and bypasses `aevix.lock`:

```aev
import "std:";          // all modules, flat into the current program
import "std:text";      // only one module
```

| Module | Contents |
| :--- | :--- |
| `std:text` | `is_empty`, `repeat`, `pad_left`, `pad_right`, `index_of`, `last_index_of`, `count`, `strip_prefix`, `strip_suffix`, `equals_ignore_case` |
| `std:io` | `read_file`, `write_file`, `read_line`, `read_all`, `print_line`, `print_lines` |
| `std:math` | `clamp`, `pow_int`, `fact`, `gcd`, `lcm`, `is_even`, `is_odd`, `pi`, `e` (float `sqrt`/`sin`/`cos`/`tan`/`log`/`exp`/`floor`/`ceil`/`pow` are builtins) |
| `std:collections` | slice helpers and monomorphic hash maps/sets |

`gcd(a, b)` and `lcm(a, b)` return nonnegative signed 32-bit results
regardless of input sign. `gcd(0, 0)` and `lcm(a, 0)` (or `lcm(0, b)`)
return zero. A result too large for `int` raises the standard numeric
conversion error instead of wrapping.

The `std:io` helper `read_all()` reads the remaining stdin as received, preserving blank
lines, line delimiters and embedded NUL bytes. It does not append a newline.
It returns an empty string on empty input, I/O failure, a conflicting stdin
borrow, or input longer than the signed 32-bit string length limit. For
large or untrusted input, use an explicit byte cap with `file_contents` or
read incrementally with `file_chunk` and check `file_status`.

`pad_left(s, width, fill)` and `pad_right(s, width, fill)` count width in bytes. They add whole copies of `fill`, so the result may exceed `width`. An empty `fill`, or a string already at least `width` bytes long, leaves `s` unchanged.

### Collections

`std:collections` provides in-place slice utilities (`sort_int`,
`reverse_int`, `index_of_int`, `contains_int`, `min_int`, `max_int`,
`sum_int`) and four arena-backed hash containers:

```aev
import "std:collections";

let m = new_map_str_int();
map_str_int_put(m, "hits", 7);
map_str_int_put(m, "misses", 2);
print(map_str_int_get(m, "hits"));     // 7
print(map_str_int_has(m, "misses"));   // true
map_str_int_remove(m, "misses");

let s = new_set_int();
set_int_add(s, 1);
set_int_add(s, 2);
set_int_add(s, 1);
print(set_int_size(s));                // 2
print(set_int_contains(s, 2));         // true
```

| Type | Constructor | Operations |
| :--- | :--- | :--- |
| `MapIntInt` | `new_map_int_int()` | `map_int_int_put/get/has/remove`, `keys`, `values`, `size`, `clear` |
| `MapStrInt` | `new_map_str_int()` | `map_str_int_put/get/has/remove`, `keys`, `values`, `size`, `clear` |
| `SetInt` | `new_set_int()` | `set_int_add/contains/remove`, `items`, `to_array`, `size`, `clear` |
| `SetStr` | `new_set_str()` | `set_str_add/contains/remove`, `items`, `to_array`, `size`, `clear` |

Keys are hashed with open addressing and the table grows past a 70% load
factor; string keys use `str_hash`. The containers are **monomorphic** — there
are no generics in the language yet, so `int` and `string` variants are
provided explicitly. No `free` is needed: storage lives on the arena and is
reclaimed by epoch rollback.
