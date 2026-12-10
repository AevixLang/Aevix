# Maintaining the versioned language reference

## During development

For every pull request or local feature branch, ask whether this changes any
accepted or rejected source, inferred type, observable evaluation order,
diagnostic, standard-library result, memory/lifetime behavior, or public
toolchain contract. If it does:

1. Update the relevant chapter of the **current unreleased edition** in the
   same branch, including examples, limits, and negative cases.
2. Add the before/after behavior to that edition's `CHANGES.md`; do not
   silently rewrite the old behavior.
3. Add or update a positive and (where appropriate) negative test. Prefer
   checking the installed compiler's user-facing output over a parser-only
   example. Contrast SOS and normal modes when relevant.

Keep syntax skeletons, compiler diagnostics and runtime contracts distinct.
A table of memory widths is not a public ABI guarantee: identify the actual
target and separate language-level representation, internal lowering and the
documented foreign ABI. If a promise cannot be substantiated by the pinned
source and tests, label the limitation or remove the claim.

## At release

Keep the entire edition in its own version directory. Use a copy of the
last accepted reference as the starting point for the next edition, then
edit it normally; do not make a new version resolve to an earlier edition's
pages at rendering time. Relative links follow files, not a floating branch
on GitHub. Separately keep the release's migration summary.

Before tagging, check each version's chapter links, compare the draft delta
with the actual candidate, and validate runnable examples and rejection cases
using the matching compiler. Freeze the new edition in the same release as
the code. Released editions may receive errata about already released
behavior, but must never acquire features of a later release. The released
tag and its own compiler remain the authorities for that edition.

## Local checks

```sh
python3 tools/check-language-reference.py
python3 tools/check-language-reference.py --compiler /path/to/0.13.0/aevix --edition 0.13.0
```

The first command also runs in compiler CI and checks the chapter structure,
local link paths, edition boundaries, and code fences. Cross-edition links
are reserved for navigation between an edition index and migration summary. The second additionally compares standalone
example output with committed expected bytes. Pass the corresponding
release (or a compiler built from the intended development version);
this tool does not download one or infer its version from moving branches.
Examples with external files, invalid syntax, or platform-specific runtime
behavior still need the native test suite.

If a library signature changes, regenerate the active edition's API index
from the exact reviewed source commit:

```sh
python3 tools/gen-language-stdlib-index.py --edition 0.14.0 --ref <commit>   > docs/language/0.14.0/api-index.md
```

For a frozen edition, use `--released --ref v<VERSION>`, which keeps source
links pinned to the matching release tag. The generated index is a signature
inventory; the manually reviewed chapter still explains behavior and limits.
