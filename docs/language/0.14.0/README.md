# Aevix 0.14.0 reference (unreleased)

**English** · [Русский](README.ru.md)

[All versions](../README.md) · [Changes from 0.13.0](CHANGES.md) ·
[Release scope](RELEASE-SCOPE.md) · [Concurrency design (open)](CONCURRENCY-DESIGN.md) · [Параллельность: обзор](CONCURRENCY-DESIGN.ru.md)

This edition describes intended behavior on `dev`, not a released toolchain.
It is a standalone edition with the same chapter organization as 0.13.0.
The separate change list is for readers upgrading from 0.13.0.

1. [Lexical syntax and literals](lexical.md)
2. [Types and values](types.md)
3. [Expressions, operators and evaluation](expressions.md)
4. [Declarations, statements and control flow](statements.md)
5. [Storage, references, arenas and native layout](storage.md)
6. [Modules, projects and source resolution](modules.md)
7. [Standard library and built-in operations](stdlib.md)
8. [Standard library signature index](api-index.md)
9. [Scoped cleanup with `defer`](defer.md) · [Русский](defer.ru.md)

10. [Calling C from Aevix](native-c.md) · [Русский](native-c.ru.md)
11. [Byte-exact streaming from stdin](binary-streams.md) · [Русский](binary-streams.ru.md)
12. [Arrays and slices at call boundaries](array-slice-calls.md) · [Русский](array-slice-calls.ru.md)

13. [Monotonic time and blocking waits](TIME.md) · [Русский](TIME.ru.md)

## Runnable examples

- [Control flow, record copying and references](examples/control_and_storage.aev)
- [Unicode encoding and corrected numeric behavior](examples/utf8_and_numbers.aev)
- [Call a C scalar function](examples/native_c/)
