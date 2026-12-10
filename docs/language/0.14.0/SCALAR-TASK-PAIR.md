# Scoped scalar task pair candidate

[Concurrency design](CONCURRENCY-DESIGN.md)

`task_pair_i64(worker, first, second, ref first_result, ref second_result)`
is an opt-in compiler intrinsic. The worker must be a named Aevix function
with signature `i64(i64)` by value, composed of a restricted set of local
scalar statements and expressions. It must not access globals, allocate,
call user/foreign functions, perform I/O, enter an epoch or run loops. Plain
scalar arithmetic and predicates are supported. Division and remainder
require a positive, proven constant denominator. The compiler rejects
any unclassified worker. This is a conservative boundary, not a declaration
that general Aevix functions are thread safe.

Input values are evaluated on the caller, copied into two bounded native
workers, and both workers are joined before the call returns. Output
addresses are used only by the caller after both joins; equal output
addresses fail without starting work. If the second worker cannot start,
the first is released without executing its callback.

Return codes: 0 success and both outputs written; 1 executor startup failure;
2 aliased output variables; 3 unsupported host. On nonzero return the output
values are not changed. The function itself blocks the caller until both
results are ready; it is real opt-in CPU parallelism, not asynchronous I/O,
an awaitable handle, cancellation, a persistent executor, or a public
low-level thread API. Those have separate readiness gates. This candidate
does not alter ordinary synchronous calls or the arena.
