# Named FIFO readiness experiment

**English** · [Русский](FIFO-READINESS.ru.md)

This is a candidate for nonblocking I/O, not generic async/await or
filesystem-wide nonblocking reads. It is independent of CPU workers.
A named FIFO allows another local producer to deliver a byte stream
without granting an Aevix worker access to the owner's arena.

`std:async_io.open_fifo(path)` opens a POSIX named pipe for reading with
an independently owned descriptor. It refuses regular files, directories
and a final symbolic link; it does not provide path confinement or a
security boundary for untrusted directory trees. Select a path owned by
the application or otherwise trusted. An open may still perform filesystem
metadata work. Handles stay on the synchronous owner, are not reused, and
must be closed with `close_fifo` or `defer close_fifo_on_exit`. No stdio or
normal file stream is borrowed.

`wait_fifo(handle, timeout_ms)` returns 0 for timeout, 1 for readable,
2 for hangup, or 3 for both. Zero milliseconds polls immediately. The
maximum allowed wait is 60,000 ms; an interrupted wait uses the original
monotonic deadline instead of extending it. Hangup does not imply the
queue is empty; drain readable bytes first.

`read_fifo(handle, limit)` attempts a nonblocking read of up to
1–65,536 bytes and returns `FifoChunk {data, code}`:
0 data, 1 EOF, −1 no bytes yet or interrupted, −2 invalid request,
−3 OS error, and −6 unsupported host. An open FIFO with no writer may
report EOF until a writer opens its end. These operations do not reconnect
or promise that another producer will appear. Data uses the current arena.

Open also reports −4 for exhausted handles and −5 for a path that
is not an acceptable FIFO. Only a positive value is a handle. This does
not add sockets, concurrent arena sharing, writes, a generic reactor
executor or file-system-specific I/O cancellation.
