# Concurrency design for the 0.14.0 candidate

[Release scope](RELEASE-SCOPE.md) · [Draft language reference](README.md) · [Русский обзор](CONCURRENCY-DESIGN.ru.md)

**Status: design open.** This is a work item, not accepted syntax or a
shipped runtime feature. The goals are to let programs express useful
overlap and make synchronous code predictable. The public spelling,
sharing rules, and exact implementation scope will be frozen only after the
design and a platform proof. Do not copy examples from a proposal into the
versioned syntax chapters until the matching compiler accepts them.

## Separate decisions

| Concept | User-visible question | Decision to validate |
| --- | --- | --- |
| Synchronous call | When does the caller continue? | Existing calls remain synchronous and keep their order and cleanup behavior unless the programmer opts in. |
| Asynchronous task | Can a program begin one operation and retrieve its result later? | Give each task a clear scope, explicit result/error observation, and rules for completion or cancellation. A task alone does not promise another OS thread. |
| Parallel work | Can independent CPU-bound tasks run on separate cores? | Prove two independent tasks can overlap safely on both native targets. Define which values can cross the boundary before exposing threads. |
| Asynchronous I/O | Can a pending read or write yield without blocking an entire worker? | Specify waiting, readiness, shutdown, and what remains blocking. Moving a blocking call to a worker is not the same as nonblocking I/O. |
| Synchronization | What may two tasks touch at once? | Start from explicit ownership. Choose channels/messages, explicitly synchronized shared state, or both only after the invariants are testable. |

## Candidate shape: one task model, several execution choices

A task is a result and a lifetime, not a promise to allocate a thread.
Provide different executors under one contract for starting work, observing
the result, and closing the scope:

- **Lightweight tasks for waiting and coordination.** Take multiplexing from
  [Go's goroutines](https://go.dev/doc/effective_go#goroutines) and the
  distinction between awaiting I/O and using a CPU worker from
  [.NET's async scenarios](https://learn.microsoft.com/en-us/dotnet/csharp/asynchronous-programming/async-scenarios).
  A readiness-based socket/pipe operation may suspend a task; a blocking
  filesystem or foreign call goes to an explicitly bounded blocking pool if
  supported. Do not equate background blocking I/O with nonblocking I/O.
- **Bounded CPU parallelism.** For independent chunks (parsing, reductions,
  image filters), run batches on a pool with configurable concurrency.
  Small work should be allowed to stay sequential. Define deterministic
  collection/reduction where requested, without promising scheduling order.
- **Dedicated OS thread when justified.** A stable thread is useful for
  thread-affine foreign libraries, a blocking external loop, or controlled
  low-level integration. It is an advanced opt-in, not how each task runs.
  No public priority, affinity, detach, or arbitrary shared-pointer promise
  in the first version.
- **Structured scopes.** Take the join-at-scope-exit guarantee from
  [Rust's scoped threads](https://doc.rust-lang.org/std/thread/fn.scope.html)
  as inspiration. In Aevix, define a scope that joins before owned data is
  reclaimed. This does **not** copy Rust's permission to lend arbitrary
  outer data; the first Aevix crossing rules must be narrower and deliberate.

The first candidate is **scoped tasks with explicit start, wait/result and
a bounded CPU executor**, using owned or copied inputs and independently
allocated worker state. Prove independent worker epochs and cleanup before
adding a reactor for supported asynchronous I/O. Keep dedicated threads as
a distinct second milestone unless a concrete 0.14.0 use case demands one.
The three choices are part of the design, not three promises for the release.
No syntax names are final.

### Performance contract, not a blanket claim

Measure the same algorithm, data, output, worker limit and target across a
sequential Aevix baseline, the Aevix executor and comparable implementations.
Separate task creation/cancellation overhead from actual CPU time; report
throughput, peak memory and median/tail latency. Cover many tiny tasks,
coarse CPU batches, and many idle sockets using a local reproducible workload.
Also measure failure/cleanup and mixed blocking work so throughput cannot hide
starvation. Ship claims only for measured workloads and configurations;
there is no universal fastest representation.

## Constraints visible in current source

The current native runtime uses one mutable arena cursor and epoch stack
(`cur_chunk`, `cur_off`, `frames`, `frame_depth`), and process-level file and
directory tables. These are implementation facts at
`891b63b06bb3ce3cfa2c273692ff86560f2782ef`, not a promise of thread safety.
Consequently, a generic native worker cannot safely execute arbitrary
existing code just because a thread starts successfully.

- **Ownership and lifetime:** no borrowed `ref`, slice, string or nested
  aggregate may escape its originating epoch through a task. Decide when a
  result is copied, transferred, or kept in a lifetime that the caller owns.
  A copied descriptor is not a deep copy. Shared mutable state needs a
  stated synchronization policy; it must not become an accidental default.
- **Scope and cleanup:** choose who joins tasks and when. Specify normal
  return, error, early `return`, loop exit, nested `epoch`, and `defer`.
  No task may outlive borrowed storage at a scope exit.
- **Waiting and failure:** document result ownership and error propagation;
  make cancellation cooperative if offered, and define the allowed wait
  points. Avoid introducing both arbitrary cancellation and shared mutable
  references in the first implementation.
- **Resources:** isolate or serialize runtime state deliberately. Define
  cross-task behavior for file/directory handles and stdin/stdout rather than
  calling their current global tables thread-safe.
- **Defaults and compatibility:** no existing function silently changes
  scheduling or return type. No inferred concurrency and no LLVM/Forge
  performance claim based on this design.

## Feasibility probe and next boundary

A standalone POSIX model, separate from the Aevix runtime, went through 128
two-job scopes on each of macOS ARM64 and Linux x86-64, including 64 injected
local failures. A rendezvous required both jobs to have live scratch
storage at once; a second synchronization point verified that one job's
scratch remained intact after the other cleaned up. The caller checked
only copied scalar results and failure status after joining. This verifies
the experimental ownership/cleanup model, **not** task support in Aevix or
parallel throughput.

Two subsequent **internal prototypes** narrowed the remaining risk:

| Probe | Result on macOS ARM64 and Linux x86-64 | Still unproved |
| --- | --- | --- |
| Explicit allocator state | 32 interleavings with two allocator states exercised growth, nested rollback, reset and destroy. A separate local change preserves public symbols and rejects foreign checkpoints even at the same nesting depth. | Integrating the new state into generated task entry points. |
| Bounded worker queue | Eight scopes used two workers and a single pending slot. Two live arenas overlapped; the queue rejected submissions when full or closed, drained accepted work and joined before scope exit. Results were copied scalars; each accepted job cleaned up once. | Arbitrary Aevix callbacks, task-local I/O, asynchronous waiting, resource or ownership transfer, and graceful failure under resource pressure. |

A follow-up failure probe injected **first/second worker startup failures**
and **mapping failure inside an accepted job**. On each target it checked 16
failed startups, eight accepted jobs returning `ENOMEM`, and 16 successful
jobs that were unaffected. Failed startup joined any worker already started
and accepted no jobs. Failed mapping left the allocator cursor unchanged,
allowed rollback, and reported failure without shutting down the scope.
The test exercised C scaffolding with scalar results, not compiled Aevix
tasks. A separate comparison found identical exported runtime symbols and
matching synchronous success and fatal-allocation output.

A third probe linked an ordinary **compiled Aevix function** into a C
worker harness. On each target, two workers at a time entered generated
code, met inside their first allocation with distinct live addresses, and
made a second allocation inside an explicit `epoch`. Across 16 generated
calls, each worker ended its epoch, returned the expected scalar, and left
the synchronous root state unchanged. The C harness explicitly bound each
worker's allocator; this is not a callable task API in Aevix.

The next gate is to bind a generated task entry through a supported
compiler/runtime interface and prove that values carrying task-local
addresses cannot escape, including through nested aggregates. Preserve
the existing synchronous allocation and process-exit behavior until a
separate reviewed language change says otherwise. Do not equate rejecting
work before admission with failure of a job that was already accepted.

## Acceptance examples for a first implementation

1. A synchronous version and an explicitly concurrent version process the
   same independent inputs and return the same results. Verify true overlap
   with a deterministic rendezvous on both architectures, not only a
   stopwatch.
2. Verify a task result remains valid after its task completes. Reject or
   safely copy attempted migration of an inner-epoch allocation, including
   one hidden inside a record. Verify a caller can reuse its arena after
   completion.
3. Exercise normal completion, one task failing, and early scope exit.
   Cleanup must run once, and neither worker nor caller may hang.
4. Specify controlled negative tests for unsupported sharing and
   cross-thread handles; run native race/stress and lifetime checks where
   the harness supports them. Run normal and SOS builds.
5. Freeze API/syntax and implementation boundaries together, then update the
   complete 0.14.0 reference and migration delta before tagging.

## Decisions awaiting design input

- What is the primary workflow: overlapping I/O, CPU parallel work, both,
  or an execution model different from common task APIs?
- What does an explicitly asynchronous function return, and where does its
  caller wait? Should the surface be a library, syntax, or layered?
- How are data, errors, shutdown, and ordering communicated across tasks?
- Which minimal working example must be possible in 0.14.0? Expand scope
  only after its ownership and portability gates pass.
