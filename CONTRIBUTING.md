# Contributing to Aevix

Thanks for your interest in contributing! Here are the rules that keep
the project healthy.

## The test contract

`aevix selftest` is the single gate before any merge into `dev`.

- **A feature without a test does not exist.** If you add a language
  feature, built-in, or behavioural change, there must be at least one
  positive test (the feature works) and, where applicable, at least one
  negative test (the compiler rejects the wrong usage).
- **Negative tests are permanent.** Once a negative test is committed
  (e.g. "returning from an epoch is rejected"), it may never be silently
  removed. If the language changes to allow the previously-rejected
  pattern, the test must be updated to reflect the new behaviour — not
  deleted.
- **`aevix selftest` must be green before every merge.** No exceptions,
  including hotfixes.

Language tests and golden generation use the native frontend built by `python3 bootstrap.py`.

Changes to accepted or rejected syntax, behavior, diagnostics or public APIs
must update the active version's language reference and its migration delta
in the same branch. Follow the [documentation workflow](docs/language/MAINTAINING.md).

### Reproduce compiler CI locally

On macOS ARM64, use an installed Xcode toolchain, CMake, Go 1.25+, Python 3.12
and LLVM 23. Start from a fresh checkout to reproduce the CI build.

```bash
brew install llvm nlohmann-json
export PATH="$PATH:$(brew --prefix llvm)/bin"
export SDKROOT="$(xcrun --show-sdk-path)"
python3 tools/check-changelog.py
tools/check-compiler.sh "${TMPDIR:-/tmp}/aevix-checks"
```

The script builds all native stages and both CLI tools, checks Quick Start
and a semantic diagnostic, runs the full suite with zero skips, and runs
`go test` and `go vet`. GitHub Actions stores its failure logs as a job
artifact. The workflow targets macOS ARM64.

## How we work

### Branches

```
main   = releases only (merge-commits with `--no-ff` + version tags)
dev    = the development mainline (all history lives here)
feat/* = feature branches (fork from dev, merge back with `--ff-only`)
```

- Almost all work happens on `dev` or on `feat/*` branches off it.
- `main` is touched **only** when cutting a release.
- `dev` is never rewritten or deleted. If it has advanced, rebase your
  unpublished feature branch onto it and rerun the tests.

### Commit messages

One line, English, lowercase first letter. Conventional Commits prefix
with an optional scope:

```
feat(backend): add sema stage
fix(cli): inherit stdin for input()
test: cover arena-backed slices
docs: document compound assignment
chore: ignore out.txt artifact
style: unify code comments
```

Typical scopes: `(frontend)`, `(backend)`, `(cli)`, `(tools)`.

Keep feature branch names and regular commit subjects about the change,
not the release version. Put the release version only in the
release commit subject and annotated tag. No multi-line commit
messages or Russian in regular commit subjects.

### Releasing

```bash
git switch dev
aevix selftest                              # everything must be green

git switch main
git merge --no-ff dev -m "release 0.x.x: short summary"
git tag -a v0.x.x -m "release 0.x.x"
git push origin main --tags
```

`--no-ff` is mandatory on release merges so the release fan-in is
visible in `git log --graph`.

## Code style

- **C++:** `// === Section Header ===` for major sections; `/** ... */`
  block comments for function-level documentation. English, no trailing
  period on single-line comments.
- **Go:** short English comments above the line they explain; prefix
  explains *why*, not *what*.
- **Python:** standard docstrings on modules; comments explain *why*.

## Golden corpus

`frontend/tests/corpus/` holds the language's living output contract. Every
`corpus/*.aev` paired with a `corpus/*.golden` is built through the full
pipeline (frontend -> backend -> llvm -> clang) and run with **no arguments
and empty stdin**; its stdout must exactly match the `.golden` file
(checked by `frontend/tests/test_golden.py`, part of `aevix selftest`). Files
without a `.golden` are ignored by the test.

If your change intentionally alters output, regenerate the goldens in the
same commit:

```bash
venv/bin/python tools/gen_golden.py
```

## Benchmarks

`aevix bench` builds a small (`examples/quick_start.aev`) and a synthetic large
(2000-variable chain) source through the pipeline, prints per-stage
timings, and appends a dated baseline row to `notes/benchmarks.md`
(local, Git-ignored). It is run manually when evaluating parser/codegen
performance — never by `aevix selftest`.
