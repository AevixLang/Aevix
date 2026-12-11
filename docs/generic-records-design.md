# Explicit generic records (0.16 development)

This is the initial explicit record and function subset. Inference and
standard generic collections are separate work.

```aev
struct Pair<T,U> { left: T, right: U }

let item: Pair<int,string> = Pair<int,string> { 7, "hello" };
let swapped = Pair<string,int> { "two", 8 };
print item.left, swapped.right;
```

Name type parameters on the declaration and supply concrete arguments where
you use the type or construct it. A qualified reference such as
`collections.Pair<int,string>` works after an aliased import. Records with
different type arguments are distinct types. No boxing, dynamic dispatch,
or extra tracing is introduced by this syntax: the frontend emits one plain
record for each concrete combination it encounters, and the same type and
epoch checks run on the resulting code.

This subset supports up to four type arguments per declaration and 128
distinct specializations per compilation. Nested generic arguments, recursive
generic fields, and implicit argument inference are not yet supported.
The source is still subject to the usual ownership rules; an epoch-bound
string in a specialized record may not escape that epoch.

## Functions

```aev
func first<T>(values: T[]): Option<T> {
    if (len(values) == 0) { return Option<T>.None; }
    return Option<T>.Some(values[0]);
}
let names: string[] = ["Ada", "Linus"];
let head = first<string>(names);
```

A call supplies the type arguments explicitly. Imported functions, forwarding
and recursion with the same concrete arguments use the same specialization.
Check a specialization as an ordinary function after substitution, including
the lifetime of arguments, locals, and its result. Generic diagnostics from the
existing checker may refer to a specialized function; this is a development
reference, not the final diagnostic contract.
