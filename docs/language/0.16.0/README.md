# Aevix 0.16.0 reference

**English** · [Русский](README.ru.md)

[All versions](../README.md) · [Changes from 0.15.0](CHANGES.md)

Development edition, not released. It keeps a complete copy of the previous
reference, with the 0.16 changes documented where they apply.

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

14. [Enums with data and exhaustive match](tagged-enums.md) · [Русский](tagged-enums.ru.md)

15. [Optional values and recoverable errors](result-option.md) · [Русский](result-option.ru.md)

16. [Typed files and directories](typed-io.md) · [Русский](typed-io.ru.md)

17. [User-defined generics and collections](generics.md) · [Русский](generics.ru.md)

## Runnable examples

- [Control flow, record copying and references](examples/control_and_storage.aev)
- [Unicode encoding and corrected numeric behavior](examples/utf8_and_numbers.aev)
- [Call a C scalar function](examples/native_c/)
- [Generic records, functions and collections](examples/generic_collections.aev)
