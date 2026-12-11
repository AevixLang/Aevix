#!/usr/bin/env python3
"""Check reference navigation and optionally run a version's native examples."""

import argparse
import re
import shutil
import subprocess
import tempfile
from pathlib import Path
from urllib.parse import unquote, urlsplit

ROOT = Path(__file__).resolve().parents[1]
REFERENCE = ROOT / "docs" / "language"
VERSION = re.compile(r"[0-9]+\.[0-9]+\.[0-9]+")
LINK = re.compile(r"(?<!!)\[[^\]\n]+\]\(([^\s()]+)\)")
FENCE = re.compile(r"^\s*(```+|~~~+)")
CHAPTERS = {
    "README.md", "lexical.md", "types.md", "expressions.md",
    "statements.md", "storage.md", "modules.md", "stdlib.md", "api-index.md",
}


def edition_of(path):
    if path != REFERENCE and REFERENCE not in path.parents:
        return None
    parts = path.relative_to(REFERENCE).parts
    if len(parts) < 2 or not VERSION.fullmatch(parts[0]):
        return None
    return tuple(map(int, parts[0].split(".")))


def permits_edition_link(source, target):
    origin, destination = edition_of(source), edition_of(target)
    if origin is None or destination is None or origin == destination:
        return True
    # Only the edition root's index and migration summary can lead directly
    # to another edition. Chapters and examples must stay self-contained.
    origin_page = source.relative_to(REFERENCE).parts[1:]
    destination_page = target.relative_to(REFERENCE).parts[1:]
    for suffix in (".md", ".ru.md"):
        index, changes = ("README" + suffix,), ("CHANGES" + suffix,)
        if origin_page == index and destination_page == changes and destination > origin:
            return True
        if origin_page == changes and destination_page == index and destination < origin:
            return True
    return False


def check_editions():
    editions = sorted(p for p in REFERENCE.iterdir() if p.is_dir() and VERSION.fullmatch(p.name))
    if not editions:
        raise ValueError("no versioned reference editions")
    for edition in editions:
        missing = sorted(CHAPTERS - {p.name for p in edition.glob("*.md")})
        if missing:
            raise ValueError(f"{edition.name}: missing {', '.join(missing)}")
        index = (edition / "README.md").read_text(encoding="utf-8")
        for chapter in CHAPTERS - {"README.md"}:
            if f"]({chapter})" not in index:
                raise ValueError(f"{edition.name}: missing index link to {chapter}")
    for source in sorted(REFERENCE.rglob("*.md")):
        fence = ""
        for line_number, line in enumerate(source.read_text(encoding="utf-8").splitlines(), 1):
            marker = FENCE.match(line)
            if marker:
                value = marker[1]
                if not fence:
                    fence = value
                elif value[0] == fence[0] and len(value) >= len(fence):
                    fence = ""
                continue
            if fence:
                continue
            for raw in LINK.findall(line):
                link = urlsplit(raw)
                if link.scheme or link.netloc or not link.path:
                    continue
                target = (source.parent / unquote(link.path)).resolve()
                if (target != ROOT and ROOT not in target.parents) or not target.exists():
                    raise ValueError(f"{source.relative_to(ROOT)}:{line_number}: invalid link {raw}")
                if not permits_edition_link(source, target):
                    raise ValueError(
                        f"{source.relative_to(ROOT)}:{line_number}: cross-edition link {raw}"
                    )
        if fence:
            raise ValueError(f"{source.relative_to(ROOT)}: unterminated code fence")
    print("Checked reference chapters and links:", ", ".join(p.name for p in editions))


def run_examples(compiler, edition):
    if not VERSION.fullmatch(edition):
        raise ValueError("invalid edition")
    examples = REFERENCE / edition / "examples"
    sources = sorted(examples.glob("*.aev"))
    if not sources:
        raise ValueError(f"{edition}: no runnable examples")
    with tempfile.TemporaryDirectory(prefix="aevix-reference-") as workdir:
        for i, source in enumerate(sources):
            expected = source.with_suffix(".stdout").read_bytes()
            folder = Path(workdir) / str(i)
            folder.mkdir()
            shutil.copyfile(source, folder / "main.aev")
            (folder / "aevix.toml").write_text(
                '[package]\nname = "reference-example"\nversion = "1.0.0"\n', encoding="utf-8"
            )
            subprocess.run(
                [str(compiler), "build", "--mode", "release", "-o", "./example"],
                cwd=folder, check=True, timeout=90, stdin=subprocess.DEVNULL,
            )
            run = subprocess.run(
                [str(folder / "example")], cwd=folder, check=True, timeout=15,
                stdin=subprocess.DEVNULL, capture_output=True,
            )
            if run.stdout != expected or run.stderr:
                raise ValueError(f"{source.name}: stdout mismatch or unexpected stderr")
            print(f"{edition}: {source.name} matches its expected output")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path, help="compiler built or installed for --edition")
    parser.add_argument("--edition", help="run examples for this compiler edition")
    parser.add_argument("--examples-only", action="store_true", help="skip the link and chapter check")
    args = parser.parse_args()
    if bool(args.compiler) != bool(args.edition) or (args.examples_only and not args.compiler):
        parser.error("--compiler and --edition are required together for running examples")
    try:
        if not args.examples_only:
            check_editions()
        if args.compiler:
            run_examples(args.compiler.resolve(strict=True), args.edition)
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        parser.exit(1, f"{error}\n")


if __name__ == "__main__":
    main()
