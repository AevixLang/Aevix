#!/usr/bin/env python3
"""Exercise backup through ordinary CLI calls and synthetic local failures."""
from argparse import ArgumentParser
import os
from pathlib import Path
import resource
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
import time
import zlib


def verify(binary, folder):
    data = bytes(range(256)) * 531 + b"\x00\n\r\nfinish"
    expected = f"{len(data)} {zlib.adler32(data)}\n".encode()
    source = folder / "source.bin"
    snapshot = folder / "archive.aevb"
    restored = folder / "restored.bin"
    source.write_bytes(data)

    def invoke(*args, expected_status=0, **kwargs):
        result = subprocess.run(
            [binary, *args], cwd=folder, capture_output=True,
            timeout=10, check=False, **kwargs,
        )
        assert result.returncode == expected_status, (args, result.stderr, result.returncode)
        return result

    before = sorted(path.name for path in folder.iterdir())
    assert invoke("dry-run", source).stdout == expected
    assert sorted(path.name for path in folder.iterdir()) == before
    assert invoke("copy", source, snapshot).stdout == expected
    archive = snapshot.read_bytes()
    assert archive == b"AEVIX-BACKUP-1\n" + expected.rstrip().replace(b" ", b"\n") + b"\n" + data
    assert invoke("check", snapshot).stdout == expected
    assert not restored.exists()
    assert invoke("restore", snapshot, restored).stdout == expected
    assert restored.read_bytes() == data

    restored.write_bytes(b"retain this output")
    for damaged in (archive[:-1], archive + b"x", archive[:-1] + b"X", b"invalid\n"):
        broken = folder / "broken.aevb"
        broken.write_bytes(damaged)
        assert not invoke("check", broken, expected_status=1).stdout
        assert not invoke("restore", broken, restored, expected_status=1).stdout
        assert restored.read_bytes() == b"retain this output"
        assert not list(folder.glob(".aevix-output.*"))

    def simulated_full_disk():
        signal.signal(signal.SIGXFSZ, signal.SIG_IGN)
        resource.setrlimit(resource.RLIMIT_FSIZE, (64, 64))

    error = invoke("copy", source, snapshot, expected_status=1,
                   preexec_fn=simulated_full_disk, restore_signals=False)
    assert b"staged write failed" in error.stderr or b"cannot publish" in error.stderr
    assert snapshot.read_bytes() == archive
    assert not list(folder.glob(".aevix-output.*"))

    locked = folder / "no-stage"
    locked.mkdir()
    guarded = locked / "archive.aevb"
    guarded.write_bytes(archive)
    if os.geteuid() != 0:
        locked.chmod(0o500)
        try:
            assert b"cannot stage output" in invoke(
                "copy", source, guarded, expected_status=1,
            ).stderr
            assert guarded.read_bytes() == archive
        finally:
            locked.chmod(0o700)

    fifo = folder / "controlled-input"
    second_fifo = folder / "second-input"
    os.mkfifo(fifo)
    os.mkfifo(second_fifo)
    # First writer terminates the first scan, second holds the copy at a
    # known point. No reliance on timing a chosen regular-file size.
    first_done = threading.Event()
    release = threading.Event()

    def feed():
        with fifo.open("wb", buffering=0) as stream:
            stream.write(b"fixture")
            # Replace the pathname while the first reader holds the old
            # inode. The second open must use a distinct pipe.
            os.replace(second_fifo, fifo)
        first_done.set()
        with fifo.open("wb", buffering=0) as stream:
            stream.write(b"fixture")
            release.wait(5)

    writer = threading.Thread(target=feed, daemon=True)
    job = subprocess.Popen([binary, "copy", fifo, snapshot], cwd=folder,
                           stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    writer.start()
    try:
        assert first_done.wait(3)
        deadline = time.monotonic() + 4
        while not list(folder.glob(".aevix-output.*")) and time.monotonic() < deadline:
            time.sleep(0.01)
        assert list(folder.glob(".aevix-output.*")), "copy never entered staging"
        assert snapshot.read_bytes() == archive
        job.kill()
        job.communicate(timeout=3)
        assert job.returncode == -signal.SIGKILL
        assert snapshot.read_bytes() == archive
    finally:
        if job.poll() is None:
            job.kill()
            job.communicate(timeout=3)
        release.set()
        writer.join(timeout=3)

    print("Backup: round-trip and corruption, write limit, permissions, and forced interruption passed")


def main():
    parser = ArgumentParser()
    parser.add_argument("--aevix", type=Path, required=True)
    parser.add_argument("--aevix-pm", type=Path, help="version-matched package manager for an installed launcher")
    args = parser.parse_args()
    compiler = args.aevix.resolve(strict=True)
    example = Path(__file__).resolve().parent
    with tempfile.TemporaryDirectory(prefix="aevix-backup-acceptance-") as work:
        root = Path(work)
        manager = (args.aevix_pm.resolve(strict=True) if args.aevix_pm is not None
                   else compiler.with_name("aevix-pm"))
        binaries = []
        for name in ("first clean build", "second clean build"):
            checkout = root / name
            checkout.mkdir()
            for filename in ("main.aev", "aevix.toml", "aevix.lock"):
                shutil.copyfile(example / filename, checkout / filename)
            lock = (checkout / "aevix.lock").read_bytes()
            install = subprocess.run([manager, "install", "--locked", "--offline"],
                                     capture_output=True, cwd=checkout, timeout=30, check=False)
            assert install.returncode == 0, install.stderr
            assert (checkout / "aevix.lock").read_bytes() == lock
            binary = checkout / "backup"
            build = subprocess.run([compiler, "build", "--mode", "release", "-o", binary],
                                   capture_output=True, cwd=checkout, timeout=60, check=False)
            assert build.returncode == 0, build.stderr
            binaries.append(binary)
        # Compare behavior on all hosts. macOS code signing/linker metadata need
        # not have identical bytes; validate the Linux binary bytes separately.
        if sys.platform.startswith("linux"):
            assert binaries[0].read_bytes() == binaries[1].read_bytes()
        verify(binaries[0], root)


if __name__ == "__main__":
    main()
