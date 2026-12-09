# Standard library work for the 0.14 candidate

**English** · [Русский](STDLIB-PLAN.ru.md) · [Release scope](RELEASE-SCOPE.md)

The modules below are planned, not a claim that the APIs already exist. Keep
the language semantics and the LLVM default intact. Prioritize a small API
with explicit failure and ownership over a long list of untested wrappers.

| Order | Module or area | Minimum useful scope | Release gate |
| --- | --- | --- | --- |
| 1 | `std:terminal` | Report output terminal and dimensions; screen/cursor/color helpers; scoped input of local keys with bounded waits and restoration. | Pseudoterminal tests on macOS and Linux for resize, pipes, timeout, UTF-8/escape behavior, Ctrl+C and cleanup. Exercise a small terminal program without a project-specific C bridge. |
| 2 | `std:time` | Monotonic time, bounded waits and checked durations; calendar/time zones deferred. | Monotonicity, invalid durations, interrupt behavior, no overflow and timeout tests without relying on precise scheduling. |
| 3 | `std:task`, `std:sync` | Scoped jobs, result/error/join, bounded worker pool and queue; specify cancellation versus drain. Keep synchronous use simple. | Native compiled workers, ownership isolation and tests for overload, partial start, interruption and deterministic cleanup; no public claim based only on a C prototype. |
| In parallel | `std:io`, `std:path` | Finish reliable heap-bounded I/O, differentiated file errors, explicit path operations and atomic writes; no duplicate filesystem API. | Empty files, named pipes, bounds, permissions and exact bytes; document lexical path helpers versus filesystem guarantees. |
| In parallel | `std:text`, `std:utf8` | Finish padding correctness and UTF-8 encoding; keep byte-length semantics explicit. | Empty fill, Unicode boundaries, surrogate rejection, embedded NUL, and normal/SOS output parity. |

Async I/O and low-level threads remain part of the concurrency workstream:
separate their guarantees from CPU work and synchronous calls. Scope any
public API to what the memory model and runtime can actually enforce. More
wrappers do not make a shared arena or process I/O registry thread-safe.

Networking, databases, GUI toolkits and calendar/time zones are not mandatory
for this release. Each accepted addition updates the versioned EN/RU reference,
the migration delta, and one runnable example. See the [release checklist](RELEASE-SCOPE.md).
