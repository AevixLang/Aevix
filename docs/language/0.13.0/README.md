# Aevix 0.13.0 reference

**English** · [Русский](README.ru.md)

[All versions](../README.md) · [0.14.0 changes](../0.14.0/CHANGES.md)

This edition describes the release tag `v0.13.0`, source commit
`f6f6827efc657e00c1289417b3e274b98fc7a768`. It does not describe
unreleased behavior. It uses the LLVM-backed native toolchain in the release;
the separate Aevix-Forge project does not define the language contract.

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

## Runnable examples

- [Control flow, record copying and references](examples/control_and_storage.aev)
- [Call a C scalar function](examples/native_c/)
