# User-defined generics and collections

**English** · [Русский](generics.ru.md)

A type parameter stands for one concrete type. Declare parameters on a
function or a record, and pass their types explicitly in the same order at
the use site. Public modules can export these declarations with `pub`.

```aev
struct Box<T> { item: T }
func wrapped<T>(item: T): Box<T> { return Box<T> { item }; }

let points = wrapped<i64>(42);
let label = wrapped<string>("forty-two");
```

A `Box<i64>` and `Box<string>` are distinct nominal types, even when two
specializations share the same size. A value does not carry a runtime type
tag for its generic arguments. After substitution the compiler checks the
concrete signatures, ownership, references, arena escapes and cleanup
normally; it does not bypass those checks or introduce boxing. For concrete
storage rules, see [Storage and lifetime](storage.md).

Explicit type arguments can be forwarded from another generic declaration.
A generic function may call the same concrete specialization recursively.
The frontend materializes each concrete combination once within the build
and limits specialization growth. Incorrect arity, mismatched concrete types,
or invalid use of a substituted type are errors. There is no implicit
type-argument inference, user-declared trait system, or arbitrary nesting of
type applications in this edition.

When a generic call has the wrong type or arity, the diagnostic identifies
the use in the calling file and names the location of the generic declaration.
When a substituted body violates a lifetime rule, the primary diagnostic stays
on that body and names the first instantiation that required it. Imported
modules keep their original source paths.

## Collections

| Type | Supported inputs | What it offers |
| --- | --- | --- |
| `List<T>` | Supported concrete value types | Growable indexed sequence; `list_get` and `list_pop` return `Option<T>`. |
| `StringMap<T>` | String keys and supported concrete values | Hash lookup, replacement, and removal. Missing and zero are different. |
| `OrderedSet<T>` | Comparable numeric values, including integers and floats | Sorted indexing and binary-search membership; duplicate insert returns false. |

Open these with `import "std:collections" as collections;`. Collections
own arena storage and reject operations from another epoch. Pass a collection
with `ref` to mutate it; assigning its descriptor does not deep-copy the
backing array. The list grows to 1,048,576 elements; the dictionary grows to a
table with 1,048,576 slots at a 75 percent load boundary; the ordered set supports
at most 65,536 elements and rejects NaN as a key. An ordered set insertion or
deletion can shift later elements. The legacy monomorphic collections remain.

See [the runnable example](examples/generic_collections.aev) for a program
using multiple concrete types.
