# Explicit scalar tasks

**English** · [Русский](TASK.ru.md) · [Concurrency design](CONCURRENCY-DESIGN.md)

`std:task` is a bounded **CPU** executor on macOS and Linux. It is not a
general coroutine runtime, a replacement for normal synchronous calls, or an
async I/O API. The main thread can keep working after submission; taking
a result and closing the pool can block.

## Creating and using the single owner

`task.open(workers, capacity): int` starts one executor for the process.
Use 1–8 workers and at least that many slots, up to 64. Positive results are
pool IDs. Returns −1 for invalid dimensions, −2 if a pool is active,
−3 for an unsupported host, and −4 if startup or ID allocation fails.
Partial startup does not admit work. Call the API only from synchronous
owner code, never from native threads.

`task_submit_i64(pool, worker, value): int` accepts a statically named checked
`i64(i64)` Aevix function. See [the worker policy](SCALAR-TASK-PAIR.md).
The input is copied, never borrowed. The API returns a positive job ID,
0 for no free slot, −2 for a stale/invalid pool, −3 for an unsupported host,
or −4 if IDs run out. Jobs reserve space including queued, running, completed
and canceled states until taken or until pool close. Queue selection follows
submission order; job completion and worker choice need not.

`task.take_i64(pool, job, ref result): int` waits if needed and consumes the ID
on success (0) or cancellation (1). Cancellation leaves the result untouched.
−2 means a stale or invalid ID; −3 is unsupported. Result storage is touched
only on the owner thread. `task.cancel(pool, job)` returns 1 for a queued
job it canceled, 0 for an existing job no longer queued, −2 for a stale ID
and −3 if unsupported. Running jobs are never interrupted.

`task.close(pool): bool` drains accepted work and joins the workers, then
releases uncollected entries, invalidating the pool and all its job IDs.
The void form `task.close_on_exit(pool)` is suitable for `defer`.
A closing scope cannot drop worker-owned pointers into the arena: this API
does not transfer references, strings, arrays, files, or other resources.
Normal process exit also drains an open pool; forced termination need not.
