# Scoped cleanup design

Status: design only. The 0.10 Report uses explicit file closure. No public
syntax is promised before the compiler can preserve lexical lifetime and
cleanup order across every exit path.

## Smallest prototype

`defer cleanup(handle);` would allow a direct declared Aevix function returning
void. Arguments are evaluated left to right at registration and captured by value.
Start with scalar integers, floats, booleans and enums. Reject reference,
string, array, struct and any borrowed arena-backed argument. Capture cannot
introduce a hidden return or change definite-return analysis. Keep `defer`
contextual to avoid invalidating existing identifiers where possible.

## Compiler requirements

Each compiled lexical scope tracks cleanup events. On a taken exit, generate
events in reverse lexical order for exactly the scopes exited. Interleave defer
calls and each epoch rollback: inner cleanup runs before inner rollback and
outer cleanup after inner rollback but before outer rollback. One combined
rollback after all callbacks is not equivalent. Evaluate a return expression
before any cleanup, preserve the value across cleanup, and keep scope state for
the next code-generation branch. Check the hand-emitted bodies of `match` and
`hot`, which do not currently share ordinary block generation. Implement
callee/argument rewriting for aliased imports as part of the AST path.
Process abort, an explicit exit, and a runtime trap do not guarantee cleanup.

## Acceptance before syntax is enabled

- LIFO, argument capture once, no late re-read, early and fallthrough returns.
- Taken and untaken branches; default match arms; nested hot blocks.
- Break and continue from each loop shape without running a surviving scope.
- Nested epoch ordering under at least 5,000 iterations with allocation in
  cleanup; verify callable resources are released before their epoch rollback.
- Aliased import and invalid declarations, late-lived references, captures of
  aggregates, non-void targets, and placements outside executable blocks.
- Native selftest and LLVM module verification without weakening existing
  arena/lifetime regressions.
