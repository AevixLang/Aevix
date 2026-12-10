# Arrays and slices at call boundaries

[Reference](README.md) · [Русский](array-slice-calls.ru.md)

The parameter type says what is copied or borrowed. The difference matters
when a function writes to an element, even if all the callers use `a[0]`.

| Parameter | What the example changes |
| --- | --- |
| `a: int[2]` | The callee writes its own fixed-array copy. The caller still sees its original elements. |
| `a: ref int[2]` | The callee writes the caller's fixed array through an exact-type lvalue. At the call site `ref` may be spelled or omitted. |
| `a: int[]` | The descriptor is passed by value, but an element write reaches the shared backing buffer. This is not a deep copy or a reference to the caller's binding. |
| `a: ref int[]` | Rejected: open-array parameters cannot be passed by reference. Passing an ordinary slice still permits changing its elements. |

Run [array_slice_calls.aev](examples/array_slice_calls.aev) with
`aevix run array_slice_calls.aev`. The output is:

```text
9
1
8
7 7
6 7
```

- The first three lines separate the fixed-array copy from the borrowed fixed
  array. In the fourth, both slice descriptors point to the same elements.
- The example takes an independent snapshot of the nonempty `int[]` by
  allocating another slice and copying each scalar. Copying descriptors is
  insufficient. With aggregate elements containing their own slices, copying
  the elements still does not duplicate those nested backing buffers.
- Both long-lived buffers are allocated before entering the `epoch`.
  The scratch buffer is used inside it, and only its scalar element value
  is written to the surviving slice. Leaving the epoch does not undo that
  write to older storage.

Assigning the inner descriptor itself to an outer variable is different.
Both editions reject this program:

```aev
let outer: int[] = new int[2];
epoch {
    outer = new int[3];
}
```

Allocate the result in the surviving scope before entering the epoch, or
return a scalar summary instead of a view into scratch memory. A copy of a
slice descriptor does not extend the allocation's lifetime. See
[storage and epochs](storage.md) and [aggregate type rules](types.md).

## Argument order: keep a copy before a later write

Ordinary Aevix call arguments are evaluated left to right. In
[the fixed-array example](examples/array_call_order.aev), the first argument
copies `a` with `a[0] == 1`. The middle argument calls `update(ref a)` and
writes `9` to the caller's array. The last argument takes a new copy that
already includes the write. The function prints `1 9` and the caller
prints `9`. This is a fixed array of scalars; it does not imply a deep copy
of a slice's backing buffer.

Two distinct arrays may be supplied to two reference parameters of the
matching type. Passing the same variable to both is rejected during
semantic checking, not deferred to runtime. See
[function calls and references](expressions.md#function-calls-and-references).

## Pass a fixed-array result by value

A function that returns `int[2]` can feed another function with an
`int[2]` value parameter directly: `head(make_pair(7))`. The element type
and length must both match. This does not turn the returned value into
writable storage at the caller: `change(ref make_pair(7))` is rejected
because a `ref` parameter needs an lvalue. In this edition, write
`let pair = make_pair(7);` before indexing the result rather than
`make_pair(7)[0]`. The named array can then be indexed or used by reference.

[Run the example](examples/array_return_argument.aev): it prints `7` for
a directly passed result, then `9 2` for the named array's two elements.
