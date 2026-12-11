# Typed files and directories

[Русская версия](typed-io.ru.md)

Import `std:io` for the additive 0.15 functions. Older functions and numeric
status codes remain available. Byte strings, not text encodings, cross this
API. Empty data is not a failure or end of file.

| Function | Contract |
| --- | --- |
| `open_input_result(path)` | Positive handle or structured open error. Close with `file_close`. |
| `open_directory_result(path, max_entries)` | Positive directory handle or structured error. Close with `dir_close`. |
| `read_file_result(path, max_bytes)` | Opens, reads at most the stated limit, and closes on all results. Returns the complete bytes or no bytes and a structured error. |
| `read_chunk_result(handle, max_bytes)` | Exact raw contents, 1–65,536 bytes per successful chunk; `End` on clean EOF. |
| `read_line_result(handle, max_bytes)` | One line without LF or CRLF separator; a blank line is `Data("")`. |
| `next_entry_result(handle)` | One raw name, `End` or `Failed`; no order guarantee. |
| `replace_file_result(path, bytes)` | POSIX staged replacement; publishes only after successful write and close. Existing target is intact on failure. |

Structured errors contain `operation`, `kind` and the input `path`. Checked
open operations classify absence and denial when the OS reports them.
Read and directory caps can report `Limit`. Negative ranges can report
`InvalidArgument`; unmapped failures, including atomic-stage and commit
errors for which the runtime exposes only a boolean, are reported as `Io`.
The supplied path is a borrowed value stored by descriptor, not a separately
allocated copy. For stream operations a caller already owns the handle and
knows its path. Their `ReadOutcome` keeps `Data`, `End`, and `Failed` distinct
without nesting an Option in a Result.

Read data belongs to the current arena scope. Use an epoch around each block
when streaming; consume it before that epoch ends and retain any needed
scalar counts separately. This does not turn blocking calls into nonblocking
ones. Data and destination permissions must still be trusted. Atomic
replacement does not imply power-loss durability or preservation of inode
metadata.
