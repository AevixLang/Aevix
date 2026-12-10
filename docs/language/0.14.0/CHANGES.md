# Aevix 0.14.0 draft: changes from 0.13.0

**English** · [Русский](CHANGES.ru.md) · [Reference](README.md) · [Release scope](RELEASE-SCOPE.md) ·
[0.13.0 reference](../0.13.0/README.md)

Status: unreleased. This page describes the tested draft snapshot, not a
claim that it has shipped. Baseline: release tag `v0.13.0`.

## New capabilities

- **Nonblocking FIFO input:** `std:async_io` reads named POSIX pipes, with
  readiness polling, an explicit deadline and different outcomes for EOF
  and temporarily unavailable data. See [the FIFO contract](FIFO-READINESS.md).

- **Bounded scalar CPU tasks:** use a checked pair of workers or an explicit
  `std:task` executor, with copied inputs, bounded outstanding jobs, and
  pending-only cancellation. These APIs do not promise arbitrary worker
  code or async I/O. See [the task contract](TASK.md) ([Русский](TASK.ru.md)).

- **Lexical POSIX paths:** `std:path` adds absolute-path testing, basename
  and parent extraction without opening files or resolving symlinks. See
  [the path contract](PATH.md) ([Русский](PATH.ru.md)).

- **Monotonic time:** `std:time` measures elapsed time and offers checked,
  bounded blocking waits with explicit interruption. It is not a UTC clock
  or an async timer. See [the time contract](TIME.md) ([Русский](TIME.ru.md)).

- **Bounded reads:** `std:io.read_file_bounded` and `read_stdin_bounded`
  distinguish successful empty input from failure or an exceeded byte limit.
  See [file utilities](../../file-utilities.md). Existing convenience calls remain available.

- **Terminal output:** `std:terminal` distinguishes a POSIX output TTY
  from redirected stdout, reports the current viewport without consuming
  stdin, and supports checked ANSI cursor and true-color commands.
  Redirected output gets no escape bytes. See [the output contract](TERMINAL.md).
- **Terminal input:** `std:terminal` adds explicitly opened, bounded local
  keyboard sessions without Enter. Input ownership, key codes, timeouts,
  and restoration are described in [the keyboard contract](TERMINAL.md#local-keyboard-sessions).

- **Unicode encoding:** The `std:utf8` module's `utf8_encode(scalar)` returns
  `Utf8Encoding {ok, text}`. Valid Unicode scalar values produce the shortest
  UTF-8 byte sequence, including one zero byte for U+0000. Negative values,
  surrogates, and numbers above U+10FFFF produce `{false, ""}`. The resulting
  text uses the current arena. Byte offsets and the meaning of `string` are
  unchanged. See [the encoder contract](../../stdlib-utf8.md#encode-a-scalar).
- **Checking an individual project file:** `aevix check FILE --project`
  supplies the nearest manifest's native signatures, located from the
  file directory rather than the shell's working directory. It does not
  link or validate native object files. An explicit file check without the
  flag keeps its standalone behavior. See
  [JSON diagnostics and file selection](../../cli-json-diagnostics.md).

## Corrected behavior

| Surface | Aevix 0.13.0 | Aevix 0.14.0 draft |
| --- | --- | --- |
| `to_int(string)` | An out-of-range decimal prefix could enter signed overflow; the old result was not a safe contract. | Signed 32-bit endpoints are exact; a decimal prefix outside the range returns 0. Leading ASCII space, tab, LF, CR and a leading minus are accepted; a plus is not. Trailing non-digits end the prefix. |
| `pad_left`, `pad_right` | Empty fill could prevent the loop from making progress. | Empty fill returns the original string. Nonempty fill still appends or prepends whole copies until the minimum **byte** width is met; it does not truncate. |
| `std:io`: `read_all()` | A blank line could be mistaken for EOF; a missing final newline could be synthesized. | Reads remaining stdin bytes exactly through EOF, including blank lines, CRLF and an unterminated final line. Returns empty on failure and closes the stream handle, not the process's stdin descriptor. |
| `std:io`: `read_file(path)` | Convenience wrapper used the seek-based `read(path)`; a POSIX named pipe could return empty despite having data. | Uses the file stream API to read exact bytes through EOF, and releases the handle. Failure still returns an empty string. A pipe may block until its producer closes; raw `read(path)` is unchanged. |
| `gcd(a,b)`, `lcm(a,b)` | Some negative and extreme inputs yielded incorrect signs; `lcm(0,0)` divided by zero. | Results are nonnegative if representable as `int`; otherwise the checked conversion fails. `gcd(0,0)=0`; `lcm` is zero when either operand is zero. |
| Unary `-` on a computed `f32` | Some uses generated invalid LLVM IR and failed to compile. | Negates the `f32` value without widening it and flips the sign of zero. The type of unannotated negative float literals is unchanged. |
| Conversion of `u8` items in `for … in` loops | Values above 127 could be misread as signed bytes, producing a negative result or an unsigned conversion error. | A known `u8` element retains its unsigned type; for example, converting a loop item holding byte 255 to `i32` yields 255, not −1. Signed `i8` items still sign-extend. |
| Unsigned `u16`, `u32`, and `u64` items in `for … in` loops | LLVM could treat the implicit item as signed; for example, directly printing the maximum `u32` item could produce −1. | Fixed arrays and slices preserve the unsigned element type for printing, widening, and comparisons. Signed elements keep their existing behavior. |
| In-range literals in calls to narrow integer parameters | `check` could accept a literal for `i8`, `u8`, `i16` or `u16` while the native build rejected it. | Ordinary by-value Aevix calls materialize the in-range literal at the parameter width. Out-of-range literals and implicit narrowing of variables remain errors. Native C and `ref` calls are unchanged. |
| Invalid range spellings | `..<` was the supported half-open range. Other spellings failed with less useful diagnostics. | `..` and `..=` remain invalid and receive a diagnostic suggesting `..<`. This is not a grammar addition. |

## Compatibility and tooling

- No new storage type, ownership rule, or operator is introduced by this
  batch. Existing checked integer conversions and SOS evaluation rules
  remain the same; new coverage compares checked conversions on both builds
  and tests ordered string maps against an independent Python oracle.
- The byte-returning `read_file` and `read_all` convenience calls still
  cannot distinguish successful empty input from failure. Use the explicit
  stream functions and status codes when that distinction matters.
- The republished reference is a documentation change, not a syntax change.
  LLVM remains Aevix's default native backend. Forge and the VS Code
  extension have their own repository, version, tests and release decisions.

[Concurrency](CONCURRENCY-DESIGN.md) has a working scalar executor in the draft;
there are no async keywords, general async I/O or public low-level thread APIs.
