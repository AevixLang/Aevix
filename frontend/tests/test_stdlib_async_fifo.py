"""Nonblocking FIFO ownership and bytes through the real Aevix compiler."""
import errno
import os
from pathlib import Path
import select
import subprocess
import time

import pytest

ROOT = Path(__file__).resolve().parents[2]
CLI = Path(os.environ.get("AEVIX_TEST_CLI", ROOT / "aevix"))

SOURCE = '''
import "std:async_io" as io;
func program() {
    let h = io.open_fifo(arg(0));
    if (h <= 0) { print h; return; }
    defer io.close_fifo_on_exit(h);
    let initial = io.read_fifo(h, 4);
    let invalid = io.read_fifo(h, 0);
    print initial.code, len(initial.data), invalid.code;
    stderr_line("reader-live");
    let ticks = 0;
    let event = io.wait_fifo(h, 10);
    while (event != 1 && event != 3 && ticks < 1500) {
        event = io.wait_fifo(h, 10);
        ticks += 1;
    }
    print event == 1 || event == 3;
    let first = io.read_fifo(h, 2);
    let second = io.read_fifo(h, 4);
    print first.code, second.code;
    stdout_put(first.data);
    stdout_put(second.data);
    print "";
    // The writer can still be open briefly after the reader consumes its bytes.
    // Wait for that endpoint to close, not just for its last successful write.
    let eof = io.read_fifo(h, 4);
    let retries = 0;
    while (eof.code == -1 && retries < 300) {
        io.wait_fifo(h, 10);
        eof = io.read_fifo(h, 4);
        retries += 1;
    }
    print eof.code, len(eof.data);
    let closed = io.close_fifo(h);
    let already = io.close_fifo(h);
    let stale = io.read_fifo(h, 4);
    print closed, already, stale.code;
}
program();
'''

@pytest.mark.skipif(os.name == "nt", reason="POSIX named FIFO")
@pytest.mark.parametrize("sos", [False, True])
def test_owned_fifo_processing(tmp_path, sos):
    (tmp_path / "main.aev").write_text(SOURCE)
    (tmp_path / "aevix.toml").write_text('[build]\nentry = "main.aev"\n')
    exe = tmp_path / "run"
    p = subprocess.run([CLI, "build", "-o", exe, *(["--sos"] if sos else [])],
                       cwd=tmp_path, capture_output=True, timeout=60)
    assert p.returncode == 0, p.stderr.decode(errors="replace")
    regular = tmp_path / "input.txt"
    regular.write_text("not a FIFO")
    fifo = tmp_path / "pipe"
    os.mkfifo(fifo)
    link = tmp_path / "linked-pipe"
    link.symlink_to(fifo)
    for refused in (regular, link):
        p = subprocess.run([exe, refused], capture_output=True, timeout=4)
        assert (p.returncode, p.stdout, p.stderr) == (0, b"-5\n", b"")
    p = subprocess.Popen([exe, fifo], stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    try:
        assert select.select([p.stderr], [], [], 5)[0]
        assert p.stderr.readline() == b"reader-live\n"
        deadline = time.monotonic() + 4
        while True:
            try:
                fd = os.open(fifo, os.O_WRONLY | os.O_NONBLOCK)
                break
            except OSError as exc:
                if exc.errno != errno.ENXIO or time.monotonic() >= deadline:
                    raise
                time.sleep(0.005)
        payload = b"\x00A\r\n\xff"
        try:
            assert os.write(fd, payload) == len(payload)
        finally:
            os.close(fd)
        stdout, stderr = p.communicate(timeout=6)
        assert (p.returncode, stdout, stderr) == (
            0, b"1 0 -2\ntrue\n0 0\n" + payload + b"\n1 0\ntrue false -2\n", b"")
    finally:
        if p.poll() is None:
            p.kill()
            p.wait(timeout=3)
