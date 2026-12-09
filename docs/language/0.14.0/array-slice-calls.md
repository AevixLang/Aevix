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
