#!/usr/bin/env python3
"""Check that the two compiler changelogs describe the same release history."""

import argparse
from datetime import date
from pathlib import Path
import re


ROOT = Path(__file__).resolve().parents[1]
VERSION_HEADING = re.compile(
    r"^## \[(?P<version>\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)\] — "
    r"(?P<date>\d{4}-\d{2}-\d{2})$"
)


def release_entries(path):
    """Return the ordered release entries, reporting malformed headings."""
    entries = {}
    for number, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        if not re.match(r"^## \[\d", line):
            continue
        match = VERSION_HEADING.fullmatch(line)
        if match is None:
            raise ValueError(f"{path}:{number}: invalid release heading")
        version, released = match.group("version", "date")
        if version in entries:
            raise ValueError(f"{path}:{number}: duplicate release {version}")
        try:
            entries[version] = date.fromisoformat(released)
        except ValueError as exc:
            raise ValueError(f"{path}:{number}: invalid release date {released}") from exc
    if not entries:
        raise ValueError(f"{path}: no release headings")
    return list(entries.items())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", help="Require this release in both changelogs")
    options = parser.parse_args()
    try:
        english = release_entries(ROOT / "CHANGELOG.md")
        russian = release_entries(ROOT / "docs/ru/CHANGELOG.ru.md")
        if english != russian:
            raise ValueError("Release versions, dates, or order differ between EN and RU")
        if options.version and options.version not in dict(english):
            raise ValueError(f"Missing release {options.version}")
    except (ValueError, OSError) as exc:
        parser.exit(1, f"{exc}\n")
    print(f"Verified {len(english)} release entries in both changelogs")


if __name__ == "__main__":
    main()
