# Output terminal

**English** · [Русский](TERMINAL.ru.md) · [Standard library](stdlib.md)

`import "std:terminal" as terminal;` queries the active **standard output**
terminal on POSIX. It does not read or change standard input. This is the
output portion of the terminal module; key input and scoped terminal mode
are a later step in the [0.14 plan](STDLIB-PLAN.md).

- `is_output_tty() -> bool` is false when stdout is a file or pipe.
- `size() -> Viewport { known, columns, rows }` re-queries the viewport on
  every call. If its size is unavailable, including for a TTY with a zero
  dimension, the result is `{false, 0, 0}`. Units are terminal cells.
- `move_to(row, column)` uses one-based positions (1–65,535) and does not
  clamp to the current viewport. `clear_screen()` erases the visible screen
  without moving the cursor. `hide_cursor()` and `show_cursor()` set
  cursor visibility. If hiding a cursor, the caller should restore it
  with `defer terminal.show_cursor();`.
- `foreground_rgb(r,g,b)` and `background_rgb(r,g,b)` set SGR true color.
  Every component must be in 0–255. `reset_style()` clears SGR state.
  Assume an ANSI-capable terminal: TTY detection is not color negotiation.
- Controls return whether writing succeeded. Invalid ranges and redirected
  output return `false` without emitting any escape bytes.
  There is no implicit alternate-screen or raw-mode switch.

On Windows the draft implementation reports no POSIX terminal capabilities.
The language's normal line-based I/O remains available on all supported hosts.

[Runnable viewport example](examples/terminal_viewport.aev).
