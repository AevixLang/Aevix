# Terminal output and keyboard input

**English** · [Русский](TERMINAL.ru.md) · [Standard library](stdlib.md)

`import "std:terminal" as terminal;` queries the active **standard output**
terminal on POSIX. Only explicitly opening a key session changes standard input. Local key sessions are described below.

- `is_output_tty() -> bool` is false when stdout is a file or pipe.
- `size() -> Viewport { known, columns, rows }` re-queries the viewport on
  every call. If its size is unavailable, including for a TTY with a zero
  dimension, the result is `{false, 0, 0}`. Units are terminal cells.
- `move_to(row, column)` uses one-based positions (1–65,535) and does not
  clamp to the current viewport. `clear_screen()` erases the visible screen
  without moving the cursor. `hide_cursor()` and `show_cursor()` set
  cursor visibility. If hiding a cursor, the caller should restore it
  from a no-result wrapper registered with `defer`.
- `foreground_rgb(r,g,b)` and `background_rgb(r,g,b)` set SGR true color.
  Every component must be in 0–255. `reset_style()` clears SGR state.
  Assume an ANSI-capable terminal: TTY detection is not color negotiation.
- Controls return whether writing succeeded. Invalid ranges and redirected
  output return `false` without emitting any escape bytes.
  There is no implicit alternate-screen or raw-mode switch.

On Windows the draft implementation reports no POSIX terminal capabilities.
The language's normal line-based I/O remains available on all supported hosts.

[Runnable viewport example](examples/terminal_viewport.aev).

## Local keyboard sessions

`open_keys()` requests exclusive noncanonical, no-echo **standard input** on
POSIX. It returns a positive session handle, **0** when redirected or
unsupported, **−1** when already owned, previously used through buffered
Aevix stdin, or when the host already has its own termination handler, and
**−2** on a system failure. Use it from synchronous code only. Call it before
`input()` or `file_stdin()`. While owned, those APIs return an empty line or
failure rather than taking bytes. An ordinary terminal can be used again for
buffered input after closing; it is not safe to switch to raw after stdio has
already had a chance to buffer bytes.

`read_key(handle, timeout_ms)` accepts timeouts 0–60,000 (0 polls). It
returns bytes 0–255, arrow codes 256–259 (up, down, right, left), **−1**
for timeout/interruption of the wait, **−2** for closed/stale handle or EOF,
**−3** for invalid timeout or failure, or **−4** for an unrecognized sequence.
A lone Escape becomes 27 after a short distinction window. Partial escape
sequences can survive a timeout. UTF-8 arrives as bytes, not Unicode scalar
events. The API does not capture keys outside the active terminal.

For lexical cleanup, call `terminal.close_keys(handle)` from a void
wrapper and defer that wrapper. The bool-returning method is not itself a
valid defer target. See the [complete keyboard example](examples/terminal_keys.aev). Handles are not reused;
stale closes and double closes return false. A successful close restores the
previous input mode. Normal process exit and default SIGINT/SIGTERM/SIGHUP
also attempt restoration; forced kills and terminal failure cannot guarantee it.
Application-specific signal handlers are not overridden.
