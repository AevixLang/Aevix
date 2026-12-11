# Byte-exact streaming from stdin

[Reference](README.md) · [Русский](binary-streams.ru.md)

Use the streaming builtins when copying binary input or text whose original
line endings must survive. In Aevix a `string` can carry raw bytes, including
NUL and invalid UTF-8. Neither `file_chunk` nor `stdout_put` decodes it as
text. Builtins do not require `import "std:io"`.

| Operation | Contract |
| --- | --- |
| `file_stdin()` | Obtain a handle for stdin, or zero on failure. Closing this handle does not close the process's stdin descriptor. |
| `file_chunk(handle, limit)` | Read at most `limit` bytes without stripping delimiters. A valid limit is 1–65,536 bytes inclusive. A too-large request reports status 3; a nonpositive request reports status 2. |
| `file_status(handle)` | Query the latest operation: 0 means success, 1 means EOF, 2 means invalid handle/argument or I/O error, and 3 means the limit was exceeded. A short successful chunk still has status 0. Check the status after each read, including when it returns an empty string. |
| `stdout_put(block)` | Write the given bytes to stdout without adding separators or a newline. A false return indicates failure detected by the write; it is not a durability guarantee. |
| `file_close(handle)` | Release the handle. Use `defer file_close(handle);` inside a function after testing that opening succeeded. |

`file_next` is a line reader: it strips LF or CRLF, and an empty line is not
EOF. `file_contents(handle, limit)` reads the whole remainder into one value
with an explicit byte cap. In Aevix 0.14.0, `std:io.read_all()` reads exact bytes through EOF, but
collects them into one string and cannot distinguish failure from empty input.

## Runnable example

Download or copy [copy_stdin.aev](examples/binary-streams/copy_stdin.aev),
then run in a new directory containing that file:

```sh
cat > aevix.toml <<'EOF'
[build]
entry = "copy_stdin.aev"
EOF
aevix build -o ./copy_stdin
printf 'a\000b\r\n\n\377tail' > input.bin
./copy_stdin < input.bin > output.bin
cmp input.bin output.bin
```

The example keeps the handle outside the per-chunk [epoch](storage.md).
Each chunk is used before its epoch rolls back; its descriptor is not
retained for later. Cleanup occurs on normal EOF and on error because the
function returns through its [defer](defer.md) before the program calls
`exit`. The process returns 0 on EOF, 2 on open/read failure, and 3 on
detected stdout write failure. Streaming can block until input arrives; the
byte cap is per chunk, not a time limit or a total input limit. Earlier output
may already have been written if a later read or write fails. For replacing a
destination file as a unit, use the atomic-file operations described in the
[standard library reference](stdlib.md).
