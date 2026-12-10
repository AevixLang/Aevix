#!/usr/bin/env python3
"""Capture or verify the exact toolchain inputs for an Aevix candidate build."""
import argparse
import hashlib
import json
from pathlib import Path
import platform
import re
import shutil
import subprocess
import sys


LLVM_TOOLS = ("llvm-config", "clang", "opt", "llc", "llvm-profdata")


def output(*args):
    return subprocess.check_output(args, text=True, timeout=30, stderr=subprocess.PIPE).strip()


def fingerprint(binary, args=("--version",)):
    path = Path(binary).resolve(strict=True)
    with path.open("rb") as stream:
        digest = hashlib.sha256()
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(block)
    text = output(str(binary), *args)
    if not text:
        raise ValueError(f"{path.name} did not report a version")
    return {"version": text.splitlines()[0], "sha256": digest.hexdigest()}


def found(command):
    tool = shutil.which(command)
    if tool is None:
        raise ValueError(f"required tool not on PATH: {command}")
    return Path(tool)


def json_header_version(header):
    root = header.parent
    files = (header, root / "detail" / "abi_macros.hpp")
    for path in files:
        if not path.is_file():
            continue
        text = path.read_text(encoding="utf-8")
        parts = [
            re.search(r"(?m)^\s*#\s*define\s+NLOHMANN_JSON_VERSION_" + part + r"\s+(\d+)", text)
            for part in ("MAJOR", "MINOR", "PATCH")
        ]
        if all(parts):
            return ".".join(part.group(1) for part in parts)
    raise ValueError("could not identify the nlohmann/json headers")


def header_fingerprint(header):
    # The Homebrew/apt CMake header can include other headers in its subtree.
    # Hash relative names plus content, not host paths or directory times.
    root = header.parent
    digest = hashlib.sha256()
    for path in sorted(root.rglob("*.hpp")):
        name = path.relative_to(root).as_posix().encode()
        digest.update(name + b"\0" + hashlib.sha256(path.read_bytes()).digest())
    return {"version": json_header_version(header), "sha256": digest.hexdigest()}


def capture(args):
    system = platform.system()
    machine = platform.machine()
    if system == "Darwin" and machine == "arm64":
        target = "darwin-arm64"
        host = {"sdk": output("xcrun", "--show-sdk-version"),
                "xcode": output("xcodebuild", "-version").splitlines()}
    elif system == "Linux" and machine == "x86_64":
        target = "linux-amd64"
        host = {"libc": output("getconf", "GNU_LIBC_VERSION")}
    else:
        raise ValueError(f"unsupported release target {system}/{machine}")
    llvm = {name: fingerprint(args.llvm_bin / name) for name in LLVM_TOOLS}
    version = llvm["llvm-config"]["version"]
    if re.fullmatch(r"23\.\d+\.\d+", version) is None:
        raise ValueError(f"expected stable LLVM 23, found {version}")
    for name in LLVM_TOOLS[1:]:
        if not re.search(r"\b" + re.escape(version) + r"\b", llvm[name]["version"]):
            # Some tools put a build label before the accepted version line.
            full = output(str(args.llvm_bin / name), "--version")
            if not re.search(r"\bversion\s+" + re.escape(version) + r"\b", full):
                raise ValueError(f"{name} does not match llvm-config {version}")
            llvm[name]["version"] = version
    return {
        "schema": 1,
        "target": target,
        "host": host,
        "llvm": llvm,
        "go": fingerprint(args.go, ("version",)),
        "cmake": fingerprint(args.cmake),
        "cc": fingerprint(args.cc),
        "cxx": fingerprint(args.cxx),
        "nlohmann": header_fingerprint(args.nlohmann_header),
    }


def changed_fields(expected, actual, prefix=()):
    if isinstance(expected, dict) and isinstance(actual, dict):
        for key in sorted(expected.keys() | actual.keys()):
            if key not in expected or key not in actual:
                yield ".".join((*prefix, key))
            else:
                yield from changed_fields(expected[key], actual[key], (*prefix, key))
    elif expected != actual:
        yield ".".join(prefix)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--llvm-bin", type=Path, required=True)
    parser.add_argument("--nlohmann-header", type=Path, required=True)
    parser.add_argument("--go", type=Path)
    parser.add_argument("--cmake", type=Path)
    parser.add_argument("--cc", type=Path)
    parser.add_argument("--cxx", type=Path)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--capture", type=Path, help="create a new lock file")
    mode.add_argument("--verify", type=Path, help="check the current host against a lock file")
    args = parser.parse_args()
    try:
        for name in ("go", "cmake", "cc", "cxx"):
            setattr(args, name, getattr(args, name) or found("c++" if name == "cxx" else name))
        actual = capture(args)
        if args.capture:
            with args.capture.open("x", encoding="utf-8") as lockfile:
                json.dump(actual, lockfile, indent=2, sort_keys=True)
                lockfile.write("\n")
        else:
            expected = json.loads(args.verify.read_text(encoding="utf-8"))
            if not isinstance(expected, dict) or expected.get("schema") != 1:
                raise ValueError("unsupported toolchain lock schema")
            mismatches = list(changed_fields(expected, actual))
            if mismatches:
                raise ValueError("toolchain lock mismatch: " + ", ".join(mismatches))
        print(f"Toolchain lock checked: {actual['target']} / LLVM {actual['llvm']['llvm-config']['version']}")
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        parser.exit(1, f"{error}\n")


if __name__ == "__main__":
    main()
