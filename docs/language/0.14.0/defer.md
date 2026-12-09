# Scoped cleanup with `defer`

**Edition: 0.14.0 (unreleased).**

[Русский](defer.ru.md) · [Reference](README.md) · [Control flow](statements.md)

`defer call(...);` registers one direct call on the current lexical block.
Its arguments are evaluated once, left to right, at registration. The captured
scalar values are copied: changing a variable later does not change the
saved argument. The function itself runs only when that block is left.

## Which block runs which calls

| Control flow | When the registered calls run |
| --- | --- |
| Fall through a block | At its end, newest registration first. |
| Skip a branch or match arm | No registration in that arm runs. |
| `continue` or `break` | Leaving the iteration runs its calls and those in any nested blocks it exits; calls in enclosing scopes that remain active wait. |
| `return expr;` | Calculate the result first, then clean up the exited blocks from inner to outer, then return the already-calculated value. |
| Leave an `epoch` | Run that epoch's deferred calls before its arena rollback. On exit through multiple epochs, each epoch cleans up before its own rollback. |
| `exit(...)` or a runtime trap | Not a lexical exit. Do not rely on any deferred calls running. |

An iteration gets its own registrations, rather than accumulating callbacks
until the loop finishes. A registration at file scope belongs to the entry
program's outer block. This is synchronous cleanup; it is not asynchronous
scheduling, exception handling, or a closure.

## Allowed targets and arguments

Use a direct call to a declared, no-result Aevix function. A module-qualified
name is allowed. Parameters must be numeric or bool and passed by value.
A `ref` parameter is disallowed even if the caller omits the `ref` marker.
Strings, arrays, slices, records and enum parameters are not allowed.
An undefined name, a value that is not a direct call, a function returning
a value, and most builtins are rejected. Use ordinary calls for those cases.

`file_close(handle)` is the builtin exception: the deferred call ignores its
boolean result. Use an explicit close if you must react to a close failure.
With an atomic-output handle, closing an uncommitted handle discards staged
output: it is not a commit. See [storage and lifetimes](storage.md).
The word `defer` is contextual: `defer(4);` can still be an ordinary call to
a function named `defer`; it does not register cleanup.

## Runnable example

[scoped_cleanup.aev](examples/scoped_cleanup.aev) separates the observable
steps: evaluating arguments, exiting an iteration through `continue`, and
evaluating the return value before deferred calls. Before the final `60`
prints, the inner registrations print `11` and `12`; the two function
registrations then print `3` and the captured original `5` in reverse order.
See the [complete expected output](examples/scoped_cleanup.stdout).
