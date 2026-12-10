"""Check byte offsets and scalars against Python's strict UTF-8 codec."""

import os
from pathlib import Path
import random
import subprocess

import pytest


ROOT = Path(__file__).resolve().parents[2]


def validation(data):
    try:
        count = len(data.decode("utf-8", errors="strict"))
    except UnicodeDecodeError as error:
        return f"false {error.start} {len(data[:error.start].decode('utf-8'))}"
    return f"true {len(data)} {count}"


def decode_at(data, offset):
    if offset < 0 or offset > len(data):
        return "3 0 0"
    if offset == len(data):
        return "1 0 0"
    for width in range(1, min(4, len(data) - offset) + 1):
        try:
            scalar = data[offset:offset + width].decode("utf-8", errors="strict")
        except UnicodeDecodeError:
            continue
        if len(scalar) == 1:
            return f"0 {ord(scalar)} {width}"
    return "2 0 0"


@pytest.mark.parametrize("sos", [False, True])
def test_utf8_scalar_and_validation_oracle(tmp_path, sos):
    rng = random.Random(127)
    inputs = [
        b"", b"A\x00B", "e\u0301\r\n🌍".encode(),
        "\x7f\x80\u07ff\u0800\ud7ff".encode(),
        "\ue000\uffff\U00010000\U0010ffff".encode(),
        "👩\u200d💻".encode(),
        b"\x80", b"\xc0\x80", b"\xc1\xbf", b"\xe0\x9f\xbf",
        b"\xed\xa0\x80", b"\xed\xbf\xbf", b"\xf0\x8f\xbf\xbf",
        b"\xf4\x90\x80\x80", b"\xf5\x80\x80\x80", b"\xff",
        b"a\xe2", b"\xc2A", b"\xf0\x90\x80", b"\xe2\x82Z",
        "é".encode() + b"\x00\x80later", b"\xf0\x90\x80\x80\x80",
    ]
    inputs.extend(
        chr(rng.choice((rng.randrange(0xd800), rng.randrange(0xe000, 0x110000)))).encode()
        for _ in range(24)
    )
    inputs.extend(bytes(rng.randrange(256) for _ in range(rng.randint(1, 8))) for _ in range(24))
    lines = ["""
import "std:utf8";

func verify(buffer: u8[], length: int) {
    let text = string_from_bytes(buffer, length);
    let v = utf8_validate(text);
    print v.ok, v.offset, v.count;
    let offset = -1;
    while (offset <= length + 1) {
        let scalar = utf8_decode_at(text, offset);
        print scalar.status, scalar.scalar, scalar.width;
        offset += 1;
    }
    let out = utf8_decode_at(text, 2147483647);
    print out.status, out.scalar, out.width;
}
""", "let buffer = new u8[16];"]
    expected = []
    for data in inputs:
        for i, byte in enumerate(data):
            lines.append(f"buffer[{i}] = to_u8({byte});")
        lines.append(f"verify(buffer, {len(data)});")
        expected.append(validation(data))
        expected.extend(decode_at(data, i) for i in range(-1, len(data) + 2))
        expected.append(decode_at(data, 2147483647))
    source = tmp_path / "utf8_oracle.aev"
    source.write_text("\n".join(lines), encoding="utf-8")
    env = dict(os.environ, TMPDIR=str(tmp_path))
    env.pop("AEVIX_SOS", None)
    cli = ROOT / ("aevix.exe" if os.name == "nt" else "aevix")
    result = subprocess.run(
        [cli, "run", source, *(["--sos"] if sos else [])],
        env=env, cwd=ROOT, capture_output=True, text=True, timeout=120,
    )
    assert result.returncode == 0, (result.stdout, result.stderr)
    assert result.stdout.splitlines() == expected


def test_utf8_is_opt_in_and_does_not_change_byte_slicing(tmp_path):
    source = tmp_path / "utf8_contract.aev"
    source.write_text('''
import "std:utf8";

let text = "é🌍";
let v = utf8_validate(text);
print v.ok, v.offset, v.count;
let globe = utf8_decode_at(text, 2);
print globe.status, globe.scalar, globe.width;
let first_byte = char_at(text, 0);
let cut = utf8_validate(first_byte);
print len(text), len(first_byte), byte_at(first_byte, 0);
print cut.ok, cut.offset, cut.count;
''', encoding="utf-8")
    cli = ROOT / ("aevix.exe" if os.name == "nt" else "aevix")
    result = subprocess.run(
        [cli, "run", source], env=dict(os.environ, TMPDIR=str(tmp_path)),
        cwd=ROOT, capture_output=True, text=True, timeout=120,
    )
    assert result.returncode == 0, (result.stdout, result.stderr)
    assert result.stdout.splitlines() == [
        "true 6 2", "0 127757 4", "6 1 195", "false 0 0"
    ]


@pytest.mark.parametrize("sos", [False, True])
def test_utf8_encode_scalar_against_python(tmp_path, sos):
    rng = random.Random(389)
    scalars = [
        -2147483648, -1, 0, 1, 0x7f, 0x80, 0x7ff, 0x800,
        0xd7ff, 0xd800, 0xdbff, 0xdc00, 0xdfff, 0xe000, 0xfffe, 0xffff,
        0x10000, 0x10ffff, 0x110000, 2147483647, ord("я"), ord("🌍"),
    ]
    scalars.extend(rng.randrange(0x110000) for _ in range(120))
    scalars.extend(rng.randrange(0xd800, 0xe000) for _ in range(12))
    lines = ['''
import "std:utf8";

func verify(scalar: int) {
    let encoded = utf8_encode(scalar);
    let width = len(encoded.text);
    print encoded.ok, width;
    let i = 0;
    while (i < width) {
        print byte_at(encoded.text, i);
        i += 1;
    }
    let decoded = utf8_decode_at(encoded.text, 0);
    print decoded.status, decoded.scalar, decoded.width;
}
''']
    expected = []
    for scalar in scalars:
        lines.append(f"verify({scalar});")
        try:
            canonical = chr(scalar).encode("utf-8", errors="strict")
        except ValueError:
            expected.extend(("false 0", "1 0 0"))
            continue
        expected.append(f"true {len(canonical)}")
        expected.extend(str(byte) for byte in canonical)
        expected.append(f"0 {scalar} {len(canonical)}")
    source = tmp_path / "utf8_encoding_oracle.aev"
    source.write_text("\n".join(lines), encoding="utf-8")
    env = dict(os.environ, TMPDIR=str(tmp_path))
    env.pop("AEVIX_SOS", None)
    cli = ROOT / ("aevix.exe" if os.name == "nt" else "aevix")
    result = subprocess.run(
        [cli, "run", source, *(["--sos"] if sos else [])],
        env=env, cwd=ROOT, capture_output=True, text=True, timeout=120,
    )
    assert result.returncode == 0, (result.stdout, result.stderr)
    assert result.stdout.splitlines() == expected
