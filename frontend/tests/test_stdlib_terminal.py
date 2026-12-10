"""Aevix terminal viewport and safe output-control contracts."""
from pathlib import Path
import os
import subprocess

import pytest

ROOT = Path(__file__).resolve().parents[2]
CLI = Path(os.environ.get("AEVIX_TEST_CLI", ROOT / "aevix"))

SOURCE = r'''
import "std:terminal" as terminal;

func dimensions() {
    let v = terminal.size();
    print terminal.is_output_tty(), v.known, v.columns, v.rows;
}

dimensions();
print terminal.move_to(0, 3), terminal.foreground_rgb(0, -1, 0), terminal.background_rgb(0, 0, 256);
let line = input();
print line != "";
dimensions();
assert(terminal.move_to(2, 3) == terminal.is_output_tty());
assert(terminal.foreground_rgb(0, 128, 255) == terminal.is_output_tty());
assert(terminal.background_rgb(255, 0, 1) == terminal.is_output_tty());
assert(terminal.reset_style() == terminal.is_output_tty());
'''


@pytest.fixture(params=[False, True], ids=["normal", "sos"])
def compiled(tmp_path, request):
    source = tmp_path / "main.aev"
    source.write_text(SOURCE, encoding="utf-8")
    (tmp_path / "aevix.toml").write_text('[build]\nentry = "main.aev"\n', encoding="utf-8")
    binary = tmp_path / ("probe.exe" if os.name == "nt" else "probe")
    argv = [CLI, "build", "-o", binary]
    if request.param:
        argv.append("--sos")
    built = subprocess.run(argv, cwd=tmp_path, capture_output=True, timeout=60)
    assert built.returncode == 0, built.stderr.decode(errors="replace")
    return binary


def test_redirected_terminal_never_writes_ansi(compiled):
    p = subprocess.run([compiled], input=b"still readable\n", capture_output=True, timeout=10)
    assert (p.returncode, p.stdout, p.stderr) == (
        0, b"false false 0 0\nfalse false false\ntrue\nfalse false 0 0\n", b"",
    )


@pytest.mark.skipif(os.name == "nt", reason="POSIX pseudoterminal")
def test_terminal_tracks_resize_and_keeps_stdin(compiled):
    import fcntl
    import pty
    import select
    import struct
    import termios
    import time

    master, slave = pty.openpty()
    process = None

    def resize(cols, rows):
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))

    def receive(until):
        pieces = bytearray()
        deadline = time.monotonic() + 8
        while until not in pieces and time.monotonic() < deadline:
            if select.select([master], [], [], 0.1)[0]:
                pieces.extend(os.read(master, 8192))
        assert until in pieces, pieces
        return bytes(pieces)

    try:
        # A TTY may exist before the host knows its dimensions.
        resize(0, 0)
        process = subprocess.Popen([compiled], stdin=subprocess.PIPE, stdout=slave, stderr=subprocess.PIPE)
        prefix = receive(b"false false false\r\n")
        assert b"true false 0 0\r\n" in prefix
        assert b"\x1b" not in prefix
        resize(123, 37)
        process.stdin.write(b"unchanged\n")
        process.stdin.flush()
        rest = receive(b"\x1b[0m")
        assert b"true\r\ntrue true 123 37\r\n" in rest
        assert rest.endswith(b"\x1b[2;3H\x1b[38;2;0;128;255m\x1b[48;2;255;0;1m\x1b[0m")
        assert process.wait(timeout=5) == 0
        assert not process.stderr.read()
    finally:
        if process is not None and process.poll() is None:
            process.kill()
            process.wait(timeout=5)
        os.close(slave)
        os.close(master)


def test_terminal_intrinsics_enforce_arity(tmp_path):
    source = tmp_path / "invalid.aev"
    source.write_text("terminal_stdout_size(1);\nterminal_stdout_is_tty(1);\n")
    p = subprocess.run([CLI, "check", source], text=True, capture_output=True, timeout=15)
    assert p.returncode != 0
    assert "terminal_stdout_size() expects no arguments" in p.stderr
    assert "terminal_stdout_is_tty() expects no arguments" in p.stderr
