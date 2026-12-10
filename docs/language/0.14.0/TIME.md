# Monotonic time and blocking waits

**English** · [Русский](TIME.ru.md) · [Standard library](stdlib.md)

`import "std:time" as time;` provides a process-independent monotonic clock
for measuring elapsed time on the same host and a blocking wait. The origin
is arbitrary, not UTC or the process start time. Do not persist these timestamps
or compare samples from different hosts or boots.

| Function | Contract |
| --- | --- |
| `monotonic_ns() -> i64` | Nonnegative nanoseconds from the host monotonic clock, or `-1` on failure/unsupported platforms. Clock precision may be coarser than a nanosecond. |
| `elapsed_ns(start, finish) -> i64` | Nonnegative difference if both samples are valid and ordered, otherwise `-1`. |
| `sleep_ns(duration) -> int` | Blocks only the calling thread, for 0 to 86,400,000,000,000 ns (one day). |
| `sleep_ms(duration) -> int` | Same contract with an `int` number of milliseconds, 0 through 86,400,000. |

Wait status: **0** success (zero duration returns immediately); **−1** invalid
duration; **−2** interrupted by a signal; **−3** system error or unsupported.
When interrupted the library returns instead of retrying automatically. No
signal handlers are installed or replaced. Scheduling can make waits longer
than requested. This is not an asynchronous timer or a scheduler primitive.
macOS and Linux use POSIX monotonic time; on Windows the runtime reports
unsupported for the clock and positive waits.
