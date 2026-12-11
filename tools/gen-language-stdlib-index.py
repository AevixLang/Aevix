#!/usr/bin/env python3
"""Regenerate a documented stdlib signature inventory from an exact ref."""

import argparse
import re
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PARAMETERS = r"(?:<[A-Za-z_]\w*(?:\s*,\s*[A-Za-z_]\w*)*>)?"
FUNCTION = re.compile(r"^(?:pub\s+)?func\s+([A-Za-z_]\w*)" + PARAMETERS +
                      r"\s*\([^\n]*?\)(?:\s*:\s*[^\n{]+)?\s*(?=\{)")
TYPE = re.compile(r"^(?:pub\s+)?(?:struct|enum)\s+([A-Za-z_]\w*)(" + PARAMETERS + r")")


def git(*args):
    return subprocess.check_output(["git", "-C", str(ROOT), *args], text=True)


def inventory(version, ref, released):
    commit = git("rev-parse", f"{ref}^{{commit}}").strip()
    paths = sorted(
        p for p in git("ls-tree", "-r", "--name-only", commit, "stdlib").splitlines()
        if p.endswith(".aev")
    )
    if not paths:
        raise ValueError(f"{ref} has no stdlib sources")
    lines = [
        f"# Standard library signatures in {version}", "",
        "[Back to the reference](README.md) · [Library contracts and builtins](stdlib.md)", "",
        f"Source tree: `{commit}`.", "",
        "This index records the module's non-underscore source declarations.",
        "It does not grant foreign ABI or layout guarantees. Leading-underscore",
        "helpers are implementation details and are omitted. Builtins do not",
        "belong to any of these modules; see the library contract chapter for them.",
        "",
    ]
    total = 0
    for path in paths:
        stem = Path(path).stem
        module = "std:" if stem == "lib" else f"std:{stem}"
        repo = "AevixLanguage" if tuple(map(int, version.split("."))) >= (0, 16, 0) else "Aevix"
        link = f"https://github.com/AevixLang/{repo}/blob/v{version}/{path}" if released else f"../../../{path}"
        lines += [f"## `{module}`", "", f"[Module source]({link})", ""]
        types = []
        functions = []
        imports = []
        for line in git("show", f"{commit}:{path}").splitlines():
            if line.startswith("import "):
                imports.append(line.strip())
            if line.startswith(("func ", "pub func ")):
                fn = FUNCTION.match(line)
                if fn is None:
                    raise ValueError(f"{path}: unrecognized function signature: {line}")
                if not fn[1].startswith("_"):
                    functions.append(fn[0].strip())
            typ = TYPE.match(line)
            if typ and not typ[1].startswith("_"):
                types.append(typ[1] + typ[2])
        if types:
            lines += ["Declared types: " + ", ".join(f"`{t}`" for t in types) + ".", ""]
        if module == "std:" and imports:
            lines += ["Convenience imports:", "", "```aev", *imports, "```", ""]
        if functions:
            total += len(functions)
            lines += ["```aev", *functions, "```", ""]
    lines += [f"Indexed {total} function declarations in {len(paths)} module files.", ""]
    return "\n".join(lines)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--edition", required=True, help="edition, e.g. 0.13.0")
    parser.add_argument("--ref", required=True, help="source tag or exact commit")
    parser.add_argument("--released", action="store_true", help="use links pinned to the edition's tag")
    args = parser.parse_args()
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", args.edition):
        parser.error("invalid edition")
    if args.released and args.ref != f"v{args.edition}":
        parser.error("released inventory must be based on the exact edition tag")
    print(inventory(args.edition, args.ref, args.released), end="")


if __name__ == "__main__":
    main()
