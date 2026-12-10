# Bounded filesystem operations

Import "std:io" to use the typed open helpers, and "std:path" for lexical
path joining. Low-level streaming operations remain builtins.

| Status | Meaning |
| --- | --- |
| 0 | success |
| 1 | end of file or directory |
| 2 | invalid handle, argument, or other I/O error |
| 3 | requested or actual limit exceeded |
| 4 | file/directory absent or a parent component is not a directory |
| 5 | access denied by the OS |

- **open_input(path)** returns an FsOpenResult with a positive handle and code
  0, or handle 0 and a nonzero code. The underlying file_open_checked builtin
  returns the handle or the negated failure code. Existing file_open and
  file_create keep their 0-on-failure behavior.
- **file_chunk(handle, limit)** returns 1 to 65,536 bytes, including NUL and
  line delimiters exactly as stored. A requested size above the cap yields
  status 3, not a read; a nonpositive size is status 2. Check file_status after
  each call. A short successful final block is still status 0; the next read
  yields an empty block with status 1. Errors discard a partial result. Reuse
  a single read handle, close with file_close, and put the read/processing
  inside an epoch to reclaim each block.
- **open_directory(path, max_entries)** opens a POSIX directory and accepts a
  total cap from 0 to 65,536. The underlying dir_open builtin uses the same
  signed handle/error convention. Call dir_next, dir_status, dir_close. Each
  nonempty success contains one raw entry name; "." and ".." are excluded.
  End of directory at exactly the cap is status 1; an additional entry is
  status 3. Order is the OS enumeration order, which is not portable or
  stable under concurrent modification. Names are not necessarily UTF-8;
  they may contain newlines. Use an epoch per entry and sort in the caller if
  stable presentation order is required. Directory enumeration does not
  recursively walk, follow the returned names, or provide a snapshot.
- **path_join(base, right)** returns the nonempty side if either side is empty.
  An absolute right operand replaces the base, otherwise the operands are
  joined with a slash if needed. No normalization, symlink resolution, or
  confinement is performed. This is a lexical POSIX helper, not a way to
  validate a path from another trust boundary.

All tests target macOS and Linux. Directory enumeration reports status 2
as unsupported on native Windows. Opening a named stream uses ordinary OS
file semantics and can block, for example on a FIFO. Caps limit bytes and
entries, not wall-clock time.

## Whole-input reads with an explicit result (0.14 draft)

`read_file_bounded(path, max_bytes)` and
`read_stdin_bounded(max_bytes)` return `FsReadResult {data: string, code: int}`.
Unlike the convenience `read_file` and `read_all`, they distinguish success
with empty bytes (status 0) from failure (a nonzero status and empty data).
They preserve checked-open or read status, reject negative caps before
opening/borrowing a stream, and close every successfully opened handle.
The zero cap permits an empty stream only. Standard input itself is not
closed. On success the byte storage lives in the caller's current arena.
These are bounded whole reads, not nonblocking operations; a producer may
need to close a named pipe before a result is available.
