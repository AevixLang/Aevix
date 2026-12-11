#!/usr/bin/env python3
"""Package the source-only report codec co-hosted with an Aevix release."""

import argparse
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[2]


def prepare_sources(stage, version):
    if not re.fullmatch(r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)", version):
        raise ValueError("the official source library needs a stable exact release version")
    stage.mkdir()
    original = ROOT / "examples" / "report-format" / "parse.aev"
    # This is the same codec used by the report example, but publish only
    # its actual library interface and retain internal helpers in the module.
    source = original.read_text(encoding="utf-8")
    for decl in ("struct ReportNumber", "struct ReportRow", "func report_category_valid",
                 "func report_parse_cents", "func report_parse_row"):
        needle = "\n" + decl
        if source.count(needle) != 1:
            raise ValueError(f"official report example interface changed: {decl}")
        source = source.replace(needle, "\npub " + decl)
    (stage / "lib.aev").write_text(source, encoding="utf-8")
    (stage / "aevix.toml").write_text(
        f'[package]\nname = "aevixlanguage"\nversion = "{version}"\nentry = "lib.aev"\n',
        encoding="utf-8"
    )
    shutil.copyfile(ROOT / "LICENSE", stage / "LICENSE")
    (stage / "README.md").write_text(
        "# Official Aevix report codec\n\n"
        "This source-only library is published with the AevixLanguage releases "
        "under the qualified name `aevixlang/aevixlanguage`.\n\n"
        "It parses and validates two-column TSV reports with ASCII category slugs "
        "and signed 32-bit cents. Its implementation is the one used by the "
        "Aevix report example. Only its documented interface is exported.\n\n"
        "```sh\naevix pkg add aevixlang/aevixlanguage --as report\n```\n\n"
        "```aev\nimport \"report:lib\" as report;\n"
        "let cents = report.report_parse_cents(\"-2147483648\");\n"
        "assert(cents.ok);\nprint cents.value;\n```\n",
        encoding="utf-8"
    )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", required=True, help="exact language release version")
    parser.add_argument("--pm", required=True, type=Path, help="path to the candidate aevix-pm")
    parser.add_argument("--output", required=True, type=Path, help="path for the package asset")
    args = parser.parse_args()
    pm = args.pm.resolve(strict=True)
    file = args.output.resolve()
    if file.exists():
        parser.error(f"will not overwrite {file}")
    with tempfile.TemporaryDirectory(prefix="aevix-official-library-") as work:
        source = Path(work) / "source"
        prepare_sources(source, args.version)
        subprocess.run([str(pm), "pack", "--out", str(file)], cwd=source, check=True)


if __name__ == "__main__":
    main()
