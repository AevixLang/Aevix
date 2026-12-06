# SOS: specialization of literal Boolean calls

With `--sos`, the compiler can specialize a direct call such as
`sample(true, value)` when the declared Aevix function's first parameter is a
by-value `bool`. The function must consist of one `if` on that parameter
with two scalar integer arms, each ending with a return:

```aevix
func sample(fast: bool, value: int): int {
    if (fast) {
        return value * 3 + 1;
    } else {
        return (value * value + 17) % 97;
    }
}
```

The literal call can target an internal function containing just the selected
arm. Calls involving runtime Boolean values still use the ordinary function.
The ordinary declaration stays available and both source arms are always
checked. Arguments are still evaluated once, in normal order, and errors in
the selected arm still behave the same.

This is deliberately not general function specialization. Parameters and
results must be simple integer scalars apart from the selector. Arms may use
scalar local variables, arithmetic and simple `while` loops; calls,
references, global variables, allocations and unfamiliar constructs fall back
to the ordinary call. Functions with more than eight arguments or more than 80
checked arm AST nodes are also excluded. The compiler shares at most one
internal variant per value per function and emits at most eight in a module.

The selected branch is visible in raw LLVM IR: `sample.sos.true` contains just
the first arm. After LLVM O2, a variant may be inlined or disappear. This
transformation is not a promise of universal runtime speedup; LLVM may already
simplify the unspecialized call.
