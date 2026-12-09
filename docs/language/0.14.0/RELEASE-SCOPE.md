# Aevix 0.14.0 candidate scope

[Reference](README.md) · [Version delta](CHANGES.md)

**Goal:** make the existing language dependable and learnable. This is a
language, standard-library and developer-tooling release, not a backend
replacement. Existing valid 0.13.0 programs should continue to build,
apart from the documented corrected behavior.

## In scope

1. **A versioned language contract.** Publish a complete, verified 0.13.0
   baseline and a separate complete 0.14.0 edition: lexical grammar,
   declarations, expressions, statements, types and data layout, lifetime,
   modules, project behavior, and standard library. List every deliberate
   public behavior or syntax change in [the delta](CHANGES.md).
2. **Predictable data and I/O.** Finish strict UTF-8 encoding and the
   numeric, text padding and stream correctness fixes already in the
   candidate; cover exact bytes, failure modes, ownership and boundaries.
3. **Practical project checks.** Keep standalone checks unchanged, add
   opt-in manifest context for a source file, and preserve the JSON
   diagnostic schema. Validate the installed toolchain on a real project.
4. **Concurrency workstream.** Agree on synchronous, asynchronous and
   parallel semantics; prove a minimal safe implementation on the supported
   targets. [Design and acceptance gates](CONCURRENCY-DESIGN.md). The public
   syntax and releasable subset are not frozen.
5. **Standard library foundations.** Implement the testable
   [module plan](STDLIB-PLAN.md) ([Русский](STDLIB-PLAN.ru.md)). Prioritize
   terminal input/output and time, and add concurrency primitives only with
   their ownership and shutdown guarantees verified.
6. **Regression and packaging gates.** Compare normal and SOS builds,
   run full native suites on macOS ARM64 and Linux x86-64, preserve the
   existing signed/relocatable install behavior, and test build/run/check
   and one representative multi-module application from the installed bundle.

## Out of scope

No unrelated new syntax family, type system overhaul, replacement of the
LLVM backend, new public native ABI, or forced optimization target.
The concurrency workstream will spell out and test any new ownership boundary. Put additional ideas in the next release backlog unless
they fix a demonstrated correctness issue in the agreed scope. Forge
compatibility and VS Code packaging do not determine the Aevix language
version.

## Before tagging

- [ ] Both reference editions complete; examples and local links checked.
- [ ] Migration delta agrees with exact release content, including any
  intentional behavior/diagnostic change; no unverified version claim.
- [ ] Positive and negative tests for new or changed behavior; clean full
  native plus Go gates on both target platforms.
- [ ] Clean-bundle install, version, check, build, run and project acceptance
  pass; release files and checksums match.
- [ ] Release-only `main` and annotated version tag after separate release
  decision; no publication from this draft.
