# Explicit generic records (0.16 development)

This is the initial record subset. Generic functions, inference, and standard
generic collections are separate work.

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
