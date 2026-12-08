"""Read exact bytes from ordinary files and POSIX named pipes."""

import os
from pathlib import Path
import subprocess
import sys

import pytest


ROOT = Path(__file__).resolve().parents[2]


@pytest.mark.skipif(not hasattr(os, "mkfifo"), reason="POSIX named pipes unavailable")
def test_read_file_supports_files_and_named_pipes(tmp_path):
    (tmp_path / "main.aev").write_text(
        'import "std:io" as io;\n'
        'let contents = io.read_file(arg(0));\n'
        'if (!stdout_put(contents)) { exit(2); }\n'
        'if (!stdout_put("|")) { exit(2); }\n'
        'if (!stdout_put(io.read_file(arg(1)))) { exit(2); }\n',
        encoding="utf-8",
    )
    (tmp_path / "aevix.toml").write_text(
        '[package]\nname = "stream_read_file"\nversion = "1.0.0"\n', encoding="utf-8",
    )
    data = b"\x00intro\r\n\nbody\xff"
    regular = tmp_path / "данные.txt"
    regular.write_bytes(data)
    empty = tmp_path / "empty.txt"
    empty.touch()
    missing = tmp_path / "missing.txt"
    fifo = tmp_path / "data.pipe"
    os.mkfifo(fifo)
    cli = ROOT / "aevix"
    env = dict(os.environ, AEVIX_STDLIB=str(ROOT / "stdlib"), AEVIX_OBJECT_CACHE="0")
    env.pop("AEVIX_SOS", None)
    for mode, flags in (("normal", []), ("sos", ["--sos"])):
        program = tmp_path / f"reader_{mode}"
        built = subprocess.run(
            [cli, "build", *flags, "-o", program], cwd=tmp_path,
            env=env, capture_output=True, timeout=90,
        )
        assert built.returncode == 0, (mode, built.stdout, built.stderr)
        for path, want in ((regular, data + b"|"), (empty, b"|"), (missing, b"|")):
            result = subprocess.run([program, path, missing], capture_output=True, timeout=10)
            assert (result.returncode, result.stdout, result.stderr) == (0, want, b""), (
                mode, path, result,
            )
        # The writer opens separately so the reader can block normally waiting
        # for data. A timeout and subprocess cleanup avoid stranded pipe opens.
        with subprocess.Popen(
            [sys.executable, "-c", "from pathlib import Path; import sys; "
             "Path(sys.argv[1]).write_bytes(bytes.fromhex(sys.argv[2]))", fifo, data.hex()],
            stdout=subprocess.DEVNULL, stderr=subprocess.PIPE,
        ) as writer:
            try:
                result = subprocess.run([program, fifo, regular], capture_output=True, timeout=10)
                assert (result.returncode, result.stdout, result.stderr) == (0, data + b"|" + data, b""), (
                    mode, result,
                )
                assert writer.wait(timeout=10) == 0, writer.stderr.read()
            finally:
                if writer.poll() is None:
                    writer.kill()
