# Storage, copying and lifetimes

**English** · [Русский](storage.ru.md)

This chapter describes **Aevix 0.13.0**. Keep the **language rule** (what values and aliases do) distinct from the **LLVM implementation** (how one build lays out native data). Read [types and values](types.md) for type syntax.

## Ownership in everyday code

A by-value scalar, fixed array or record can be reassigned without reassigning the original value. A by-value string or slice is a descriptor, not a deep copy. A fixed array of slices copies its descriptors; a struct with a slice field behaves likewise. Mutating a slice element is distinct from assigning a different slice to the variable. Use distinct buffers and copy their elements if you need an independent copy. Strings are immutable as byte strings, even though a variable holding a string may be reassigned. A `ref` parameter aliases the caller's assignable slot so reassignment can be visible to the caller.

Use each arena-backed collection through its documented API. In particular a copied list record still shares its backing storage, and its capacity/length metadata is not an independent collection. A file handle is a numeric token for an explicitly managed runtime resource; rolling back memory is not a replacement for `file_close` or the appropriate atomic commit. See [file utilities](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/file-utilities.md) and [collections](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/collections.md).

See [arrays and slices at call boundaries](array-slice-calls.md) for a runnable comparison of fixed arrays, slice aliases, and a copy that survives an epoch.

## Arenas and epochs

The program has a root arena. `new T[n]` produces a zeroed slice from arena storage, and many string operations allocate there too. Allocations do not have an individual `free` operation. `epoch { ... }` saves the current arena position and restores it when control leaves the block, including by `break`, `continue` or `return` when they actually cross its boundary. Nested epochs restore only their own and more recent allocations; a root or parent allocation may be used inside a child. Backend optimizations can remove or change a physical allocation while preserving this behavior.

Do not store an inner-epoch allocation in a binding or aggregate that survives it, and do not return it as if it were owned by the caller. A string or slice descriptor copy does not extend the allocation's lifetime; the same rule applies transitively to view-like fields. The language rejects escaping slices it can diagnose; this is not a general proof of lifetime safety for manually assembled storage and native calls. Use a scalar result from scratch work, or write decoded contents into a buffer allocated in the enclosing epoch. Merely assigning metadata is not a safe copy. The growable-list API explicitly checks the creating epoch, including the implicit root. See [the tagged epoch rules](https://github.com/AevixLang/Aevix/blob/v0.13.0/Syntax.md#11-epochs-arena-rollback) and [epoch identity tests](https://github.com/AevixLang/Aevix/blob/v0.13.0/frontend/tests/test_arena_epoch_identity.py).

In the shipped runtime, allocations are grouped in chunks. Rolling back reclaims the newer chunks and restores the offset in the saved chunk. An epoch that only used space in its existing chunk needs no per-object cleanup; reclaiming several chunks takes work proportional to the chunks released. This allocator detail is not a guarantee of stack allocation, exact memory usage, or portable pointer identity.

## Native layout is not a serialization format

The released LLVM lowering uses fixed-width integers for numeric scalars, `i1` for boolean values in IR, LLVM `float`/`double` for f32/f64 and an i32 enum discriminator. An LLVM register width does not specify object alignment or a foreign ABI. A string is represented internally as a pointer plus i32 byte length; a slice uses a pointer plus i32 element count. Descriptors may contain padding. Fixed arrays hold elements inline in LLVM array layout, with an element allocation stride determined by target data layout. Record fields are laid out in declaration order; named literal order does not reorder them. The backend uses LLVM's data layout to size elements for `new`. Source code should not assume a universal pointer size, field byte offsets, struct size/alignment, or a packed representation; serialize explicitly rather than dumping native bytes.

The [documented native scalar ABI](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/native-scalar-abi.md) is narrower than internal layout. It permits matching C scalar prototypes for i32/u32/i64/u64/f32/f64 and void returns on the tested macOS ARM64 and Linux x86-64 project targets. Strings, slices, arrays, records, enums, refs, narrow integers, booleans, callbacks and varargs are not supported foreign ABI types by that contract. A linker resolving a name does not verify the C prototype. See [project native linking](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/project-native-linking.md) and the [tagged backend](https://github.com/AevixLang/Aevix/blob/v0.13.0/backend/src/codegen.cpp).
