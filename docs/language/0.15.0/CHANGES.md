# Aevix 0.15.0: changes from 0.14.0

[Reference](README.md) · [Русский](CHANGES.ru.md) · [0.14.0 reference](../0.14.0/README.md)

This guide compares versions `v0.14.0` and `v0.15.0`.

## Source and runtime

- Enums can carry a value. Construct a tagged variant with `Enum.Variant(value)`.
  In a matching arm name its payload or discard it with `_`. Existing data-free
  enums retain their behavior.
- Match on the new enum type requires all variants or a default. Only the
  selected arm runs. A payload bound in one arm is not in scope outside it.
- Wrapping an arena-backed value or selecting it through match does not
  extend its lifetime. Returning a scalar alone does not retain the arena.
- Compare or display a tagged enum by matching it and choosing a value.
  Its compiler layout is not a C ABI or storage format.

## Typed errors and file I/O

- The built-in Option and Result types use concrete type arguments, not exceptions.
- Postfix `?` propagates exactly the caller's error type and runs the existing cleanup.
- New typed file helpers distinguish empty results, EOF, and errors without changing old APIs.
- The single-file backup example tests a locked, offline build and failure before publication.

## Toolchain

The internal JSON AST advances from schema 7 to 9. Build or install matching
frontend, checker, backend and Family CLI binaries together. Recreate stored
intermediate ASTs from source instead of editing their version number.

## Distribution

See the [installation guide](../../install.md) for supported targets, system prerequisites, and package verification.
