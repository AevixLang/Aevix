# Changelog

All notable changes to Aevix are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) principles and the
project uses [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.16.0] — 2026-12-12

### Added

- Explicit generic records and functions, plus `List<T>`, `StringMap<T>`
  and `OrderedSet<T>` in `std:collections`.
- Opt-in module exports through `pub`; modules without `pub` keep their
  existing import behavior.
- Exact per-project toolchain pins, side-by-side installation, explicit
  updates and rollback after a native smoke test.
- Signed reusable LLVM component packages; keep a complete offline bundle.
- Source-only library packaging and qualified catalog lookup with explicit
  publisher status, verified package archives, and offline pinned installs.
- Compiler and package-cache inspection/cleanup with a preview, Bash and
  Zsh completions, and a [complete bilingual reference](docs/language/0.16.0/README.md).

### Changed

- Generic diagnostics connect the use and declaration locations without changing AST schema 9.
- Release candidates build and test independently installed full and split
  bundles on macOS ARM64 and Linux x86-64.

## [0.15.0] — 2026-12-11

### Added

- Enums carry typed payloads, with exhaustive matching and arm-local bindings.
- Built-in `Result<T, E>` and `Option<T>`, plus postfix `?` for returning a
  compatible error through the normal `defer` and epoch cleanup path.
- Typed filesystem operations in `std:io` distinguish blank data, EOF, and a
  structured error. Existing file helpers remain available.
- A locked Aevix backup example verifies, copies, and restores a single file
  without replacing the previous snapshot on a failed write.
- A [bilingual versioned reference](docs/language/0.15.0/README.md) with a
  [migration guide](docs/language/0.15.0/CHANGES.md) from 0.14.

### Changed

- The compiler's JSON AST uses schema 9; rebuild stored intermediate files from source.
- Native distribution checks record the toolchain inputs and exercise signed
  installation with a disposable key. This is separate from release signing.

### Fixed

- A `match` value follows the lifetime of the selected result, not its selector.
- Distribution tools find the standard C++ driver and hash archives on older Python.

## [0.14.0] — 2026-12-10

### Added

- Nonblocking named POSIX FIFO reads, bounded readiness waits and explicit EOF
  reporting in `std:async_io`.

- Terminal viewport, RGB color, cursor controls and bounded local key input
  in `std:terminal`. Nonterminal stdout never receives ANSI controls.
- Monotonic time, checked elapsed measurements and bounded blocking waits in
  `std:time`.
- Bounded scalar CPU tasks in `std:task`: asynchronous submission, wait,
  pending cancellation and draining shutdown. The compiler checks the
  supported worker subset; arbitrary functions and async I/O are not included.
- Explicit byte limits and status reporting in `std:io`, and lexical POSIX
  parent/basename/absolute helpers in `std:path`.
- Strict Unicode scalar encoding with `utf8_encode` in `std:utf8`.
- Opt-in project context for an explicit source file with `aevix check FILE --project`.
- A [versioned EN/RU language reference](docs/language/README.md) with a
  [detailed migration delta](docs/language/0.14.0/CHANGES.md).

### Fixed

- Fix a Linux build failure when LLVM assertion checks are enabled and an integer literal is materialized at a narrow width.

- Preserve exact bytes in `read_all()` and in `read_file()` on sequential streams.
- Handle signed 32-bit parsing overflow and correct signs, zero and overflow for `gcd`/`lcm`.
- Do not hang on empty text padding; suggest the half-open `..<` operator in range diagnostics.
- Preserve unsigned element types in collection loops and materialize
  in-range literals at the width of ordinary narrow integer parameters.
- Lower unary minus for computed `f32` without widening it.


## [0.13.0] — 2026-12-06

### Added

- SOS reuses proven non-escaping integer scratch space in loops, removes selected fixed-array bounds checks, and specializes small scalar calls with literal Boolean context. Dynamic and unproven cases retain their regular behavior.
- `aevix build --sos-report` emits decision counts and fallback reasons on stderr; reproducible IR and file-processing benchmarks compare both modes.
- Explicit `ref` at call sites, without removing the existing implicit syntax, and strict UTF-8 scalar decoding and validation in `std:utf8`.
- Family v2 supports a bounded read-only byte buffer and self-contained, canonically recoverable bridges; Family v1 profiles remain supported.

### Fixed

- A `ref` argument must match the declared storage type; numeric widening cannot stand in for shared storage.
- Family finds the native frontend inside installed bundles.
- Object-cache positive tests do not depend on the caller's loader environment; production rejection remains unchanged.

## [0.12.0] — 2026-12-06

### Added

- Project manifests can link trusted C objects and static archives and declare functions with explicit scalar signatures. The calibration example exercises this in debug and release builds.
- Lexical `defer` supports direct cleanup calls with scalar arguments captured by value, including cleanup during early exits.
- Growable integer and string lists, deterministic sorting, explicit map lookup results, and safer use across arena epochs.
- Bounded binary reads and directory iteration, and POSIX path joining. Aevix Catalog builds a persistent tabular index and supports `import`, `find`, and `stats`.
- `aevix-pm update --dry-run` previews dependency changes without writing pins, installed packages, or caches.
- An optional verified optimized-object cache for installed project builds. Parsing, semantic checks, and linking remain fresh; small builds bypass the cache by default.

### Fixed

- Point semantic errors at the originating file across nested imports. Distinguish a missing native link input from an unresolved symbol without overwriting the last successful executable.

## [0.11.0] — 2026-12-05

### Added

- Aevix Join combines large TSV tables by key using a pinned parser and atomic output. The million-row acceptance test compares bytes against Python.
- Schema-driven command-line argument parsing, checked i64 arithmetic, additional fixed-width conversions, and POSIX staged streaming output.

### Fixed

- Lower compatible mixed-width integer comparisons without invalid LLVM IR.
- Bound HTTP registry responses, archive extraction and request times; failed downloads leave the previous package and its pins in place.
- Point JSON import errors at the actual importing file and position, including nested imports.

## [0.10.0] — 2026-12-05

### Added

- Relocatable native toolchains, installation diagnostics, and a versioned installer with per-user and system modes. Release archives, their checksums and signing metadata are published with the GitHub release.
- Project scaffolding with `aevix new`, project build profiles and versioned machine-readable check diagnostics.
- Frozen and offline package installation with verified caches and transactional replacement; explicit validation of root-pinned dependency graphs.
- Typed bounded JSON scalar access, JSON output helpers, bounded stdin/file reads and atomic file replacement on POSIX.
- Aevix Report exercises project tests, pinned dependencies, streaming TSV and JSON output; paired C benchmarking verifies output before timing.

## [0.9.0] — 2026-12-03

### Added

- Project commands read `aevix.toml` for the build entry and test files; opt in to an explicit executable path with `aevix build -o`.
- Bounded file streams distinguish data, EOF, I/O errors, and limits; programs can stream writes and send diagnostics to stderr.
- `std:json` validates JSON syntax with byte offsets and bounded input and nesting. Streaming TSV and JSON examples exercise clean builds and pinned dependency installation.
- An independent Linux compiler workflow and a runtime benchmark complement macOS verification and the existing compiler-stage timings.

### Fixed

- A registry reinstall stages and verifies the replacement before changing an installed package or its cache. Package commands preserve build/test settings.
- `aevix run` preserves program stdout for piping, and legacy whole-file reads reject sizes before narrowing.
- Empty map and set enumeration returns a typed empty slice instead of attempting a zero-size allocation.
- Non-void functions must return a value or terminate on every reachable path. Integer division and remainder report division by zero and signed minimum divided by minus one; floating-point behavior is unchanged.

## [0.8.0] — 2026-12-03

### Added

- `aevix check` validates syntax, imports, types, and lifetime rules before code generation.
- The experimental `aevix-family` bridge validates a versioned interface, copies fixed-width integers, booleans, and flat records into a native Aevix call, and can recover the call from canonical generated source.
- Family profiles support idempotent formatting and versioned JSON diagnostics. An executable corpus covers generating, editing, and repairing typed calls.
- A reproducible compiler check script verifies the complete native pipeline, requires a complete test run, and supports the macOS ARM64 GitHub Actions workflow.

### Fixed

- Arena rollback releases chunks opened after the checkpoint.
- `new` checks array lengths and byte sizes before narrowing or allocating.
- Compound assignment accepts the equivalent `int` and `i32` scalar types.
- Test pipelines use the configured LLVM tool paths and link the runtime math library on Linux.

## [0.7.0] — 2026-12-03

### Added

- Half-open integer loops use `for i in start..<end { ... }`. The bounds are evaluated once, left to right, and the upper bound is excluded.
- Profile-guided optimization supports an instrumented build with `--profile-generate` and a rebuild with `--profile` after merging counters using `llvm-profdata`.

### Changed

- Statement `match` accepts `=>` before each block, matching the expression form. Existing `:` branches still work. Both forms reject repeated `default` branches.

### Fixed

- `break`, `continue` and `return` roll back the epochs they leave, including nested epochs.

## [0.6.0] — 2026-12-03

### Changed

- Build, run, selftest and golden generation share the native C++ lexer and parser. Python is used by bootstrap and tests. Lark and the legacy fallback have been removed.
- Bootstrap builds the full pipeline and writes CLI links to `~/.local/bin` when requested with `--install-cli`.
- The tracked Quick Start program prints `42`.

### Fixed

- `selftest` propagates pytest process statuses. Standard I/O tests use isolated temporary files.
- The lexer rejects unterminated strings and comments with a source position. The parser accepts the maximum `u64` and minimum `i64` literals.
- Constant assertions use the same numeric comparisons as runtime expressions. Wide runtime integers retain their nonzero value when checked by `assert`.
- Stack promotion stays within epoch allocations outside loops and preserves the lifetime of slices assigned to globals outside epochs.

### Known issues

- PGO through `aevix build --profile` remains experimental and fails on LLVM 23.1.0.

## [0.5.0] — 2026-11-09

### Added
- SOS Layer 1: conservative epoch bundle reduction and nested epoch fusion.
- SOS --sos: loop auto-vectorization and unroll metadata for every loop,
  plus aggressive inlining hints.
- Optional profile-guided optimization flags (`--profile`).
- SOS stack promotion: bounded integer arrays allocated inside epochs are
  stack-allocated instead of being pulled from the arena.
- Proof-carrying safety start: constant-in-bounds array indices no longer
  emit runtime bounds checks.

### Verified
- Full selftest: 571/571 green.

### Notes
- `--sos` unlocks the aggressive pass set; the base pipeline keeps O2
  defaults so behavior is unchanged without the flag.

## [0.4.1] — 2026-11-08

### Fixed
- `to_int`/`to_float` accept string slices for parsing (input workflows, examples).
- `join(arr, sep)` argument order aligned to documented order; fixed arrays supported.
- `to_int`/`to_float` builtin return types surfaced for codegen (`to_str`, `substr`, `split`, etc.).
- I/O test no longer depends on pre-created `/tmp/aevtest` directory.

### Verified
- Short-circuit `&&` / `||` phi domination: not reproduced under LLVM 23.1.
- Nested functions / closures permanent top-level ban: documented in `Syntax.md`.
- All selftest suites green (571/571).

### Notes
- No SOS/optimization changes; this is the final pre-SOS 0.4.x polish.


## [0.4.0] — 2026-11-03

### Added
- Shared package cache under `~/.cache/aevix/pkg` (`AEVIX_CACHE_DIR` / `XDG_CACHE_HOME`);
  `aevix-pm cache info/list/clean/path`; `install` reads cache first.
- Directory registry: `publish --registry <dir>` (pack + `index.json`) and
  `add <name> --registry <dir> [--version <range>]`.
- HTTP registry transport: `aevix-pm serve --root <dir> --addr :PORT`;
  `publish --registry http://...`; `add --registry http://...` fetches tarball
  and materializes under `lib/`.
- `install` fetches/materializes and verifies dependencies (git clone + cache
  warm-up; registry materialize + cache warm-up).

### Fixed
- Package manager: explicit `--rev` is now pinned instead of being overwritten
  by the newest tag in the range.
- Relative `git` URLs are resolved to absolute paths before materialization.
- `tools/cmd/aevix-pm/tags.go` restored.

### Notes
- 0.3.10 entry removed: those changes ship as part of 0.4.0.

## [0.3.9] — 2026-10-26

### Added
- **Git dependencies in `aevix-pm`** — `add <name> --git <url>` resolves the
  newest semver tag in `--version` (or an explicit `--rev`), materializes it
  under `lib/<name>/`, and pins the exact commit SHA in `aevix.lock`.
  `install` reproduces that tree from the lock; `update` re-resolves tags.
  Lock entries gain `source` and `rev`; the compiler still reads only `path`.
- **`str_hash` builtin** — stable, non-negative FNV-1a string hash exposed to
  Aevix and covered by tests.
- **Hash-backed `std:collections`** — `MapIntInt`, `MapStrInt`, `SetInt` and
  `SetStr` now use open addressing with a 70% load factor instead of linear
  search. Growth, overwrite and removal rebuild the probe table; insertion
  order is preserved. The structs gained a `slots` field.
- **Collection and package-manager tests** — hash-map/set growth, overwrite,
  removal, string keys, `str_hash` stability, and git add/install/compiler
  resolution.

### Fixed
- **`vendor` now actually skips `.git` metadata and refuses symlinks**, as
  promised in 0.3.7. It also refuses to copy a tree into itself and is
  idempotent on a second run (already-vendored deps are left alone).
- **Documentation caught up with the compiler** — `Syntax.md` now documents
  `std:`, f-strings, `%`, `str_hash`, the standard library and hash
  collections; `README.md` and the architecture docs no longer claim schema
  v5 or "stdlib reserved for the future"; the Russian mirrors are updated.
- **Committed Go binaries removed** — `tools/cmd/aevix/aevix` and
  `tools/cmd/aevix-pm/aevix-pm` are no longer tracked and are gitignored;
  `bootstrap.py` builds both.

### Notes
- A central HTTP registry and language generics remain out of scope for the
  0.3 line; remote packages are fetched from git tags, and collections stay
  monomorphic by design.

## [0.3.8] — 2026-10-26

### Added
- **Russian documentation localization** — full Russian translations of the
  official docs under `docs/ru/` (`README.ru.md`, `Syntax.ru.md`,
  `Aevix-Architecture.ru.md`, `Aevix-Manifest.ru.md`,
  `CONTRIBUTING.ru.md`, `CHANGELOG.ru.md`). The main `README.md` keeps an
  English/Russian language switcher at the top.

## [0.3.7] — 2026-10-26

### Added
- **aevix-pm vendor (hardening)** — vendor now rewrites `aevix.lock` to
  point at the copied `lib/vendor/<name>` tree, so a vendored project builds
  and runs fully offline even if the original dependency source disappears.
  `copyTree` also skips `.git` metadata and refuses symlinks.

## [0.3.6] — 2026-10-26

### Added
- **aevix-pm (P1)** — `update [name]` resolves each (path) dependency to
  the newest git tag satisfying its declared semver range; `tree` and `why`
  now traverse transitive dependency edges from nested manifests. Semver
  solver (`PickNewest` and aliases) exposed for callers.

## [0.3.5] — 2026-10-26

### Added
- **Arena-backed maps and sets** — `std:collections` gains monomorphic
  `MapIntInt`, `MapStrInt`, `SetInt` and `SetStr` (structs with
  `new`, `put`/`get`/`has`/`remove`, `add`/`contains`, growth helpers,
  `keys`/`values`/`items`). Linear search over contiguous arena arrays; both
  frontends handle the injected structs without changes.

## [0.3.4] — 2026-10-26

### Added
- **Nested function ban documented** — nested `func` declarations are
  permanently rejected; `Syntax.md` now states the rule explicitly and two
  rejection fixtures pin the diagnostic.

## [0.3.3] — 2026-10-26

### Added
- **Match expression** — `match (x) { case 1 => 10, case 2 => 20, default => 30 }`
  yields a value of the arm type. All arms must agree on type; `default` is
  required for non-enum scrutinees and may be omitted for exhaustive enum
  matches; duplicate enum variants are rejected. Numeric, float, string and
  enum scrutinees are supported. Implemented in both frontends and lowered to
  the `MatchExpr` node (new AST schema v6).

## [0.3.2] — 2026-10-25

### Added
- **Import aliases / namespaces** — `import "mod.aev" as mod;` scopes the
  module's declarations behind the alias: `mod.fn(...)`, `mod.Point` types,
  `mod.Point { ... }` literals, and `mod.Color.variant` enum access. Modules
  that export the same names can now compose; each is renamed internally to
  `alias__name` and its references rewritten, then the importing file's
  qualified references are resolved to those names. Flat imports keep merging
  as before. Both frontends implement the same rule.
- **Three-package example** — `examples/packages/` builds three local packages
  that all export an `Entity`, imported under separate aliases.

### Documentation
- `Syntax.md` documents alias-qualified access; `README.md` no longer lists
  namespaces as a limitation.

## [0.3.1] — 2026-10-24

### Added
- **`std:collections`** — `sort_int` (in-place), `reverse_int`, `index_of_int`,
  `contains_int`, `min_int`, `max_int`, `sum_int`.
- **SemVer ranges in `aevix-pm`** — `add --version` validates `^`, `~`, `=`,
  `>=`, `<=`, `<`, `>` and comma-separated ranges.

### Fixed
- **Short-circuit `&&` / `||`** — the result phi recorded the wrong predecessor
  block, so an operand evaluated in a nested block (e.g. `while (j >= 0 && arr[j] > v)`)
  read an undef value. Issue #12.
- **`assert()`** — accepts `bool` conditions in addition to integers.

## [0.3.0] — 2026-10-24

### Added
- **Standard library (`std:`)** — `std:text`, `std:io`, `std:math` ship *with*
  the toolchain and bypass `aevix.lock`. `import "std:"` loads the full surface;
  individual modules available as `std:text` etc.
- **`%` modulo operator** — full support (grammar, both frontends, sema, codegen).
- **`match` statement** — `match (x) { case V: { ... } default: { ... } }`, lowered
  to an if-chain; enums require exhaustive coverage or a `default` (checked by
  sema) and duplicate cases are rejected.
- **Float math builtins** — `sqrt`, `sin`, `cos`, `tan`, `log`, `exp`, `floor`,
  `ceil`, `pow` (LLVM intrinsics on top of the runtime).

### Changed
- **String predicates return `bool`** — `contains`, `startswith`, `endswith`
  are now typed as `bool` (docs already claimed so); codegen truncates the
  runtime's i32 to i1.

## [0.2.0] — 2026-10-13

Hardening & memory-safety release. Static checks move into a dedicated `sema`
stage that becomes the single source of truth, and `hot` regions gain real
L1-cache optimizations.

### Added
- **Dedicated sema stage** — type, scope and epoch-escape analysis split out of
  codegen into their own pipeline step (`aevix build --stage sema`).
- **`hot` region L1 optimizations** — LLVM `hot` attribute, loop
  vectorize/unroll metadata, cache-line (64-byte) aligned locals, straight-line
  allocation prefetch, and a new `opt -O2` pipeline stage that consumes the
  metadata. `epoch` inside `hot` is rejected.
- **Fixed-width types** — `i8`–`i64`, `u8`–`u64`, `f32`/`f64` with width-aware
  codegen and enforced conversion rules.
- **Enums** — named integer constants, declaration-order indices, name printing.
- **Named struct literals** — `Point { y: 2, x: 1 }`, any order, all-or-nothing
  (positional and named styles cannot mix). *Bumps AST schema v4 → v5.*
- **String builtins** — `trim`, `contains`, `replace`, `upper`, `lower`,
  `startswith`, `endswith`, `char_at`, plus per-character string indexing.
- **`rand(max)`** and **`assert(cond)`** builtins.
- **C++ frontend** — lexer, parser and import resolver rewritten in C++ (~20x
  faster); the Python frontend remains as a fallback.
- **Diagnostics with real positions** — `line`/`col` from the C++ frontend and
  the true source filename reach the CLI (previously every error showed
  `input.aev` with no position).
- **Golden output corpus and `aevix bench`**, per-source temp build dirs,
  stage timing, and `--stage` flag for running a single pipeline step.

### Changed
- **Escape checks live in sema, not codegen** — sema now models string
  provenance (literal = global constant, concat/builtin result = arena memory),
  so epoch escapes are caught one stage earlier.
- **`ref` params pass by address** with lvalue, initialization and aliasing
  rules; the `out` keyword was dropped — a single `ref` covers in/out.
- **Global `let` is backed by module globals** so function bodies can assign
  file-scope variables (previously a codegen error).
- `aevix test` renamed to **`aevix selftest`** with a formatted test runner.

### Fixed
- **Use-after-free via struct-wrapped slices** — an arena slice nested in a
  struct can no longer escape its epoch (`no-uaf` rule restored).
- **Epoch escape through struct values** — struct variables, struct literals and
  call results returning arena memory are rejected by sema.
- **Array literals of structs** compile in the annotated open-array form
  (`let a: P[] = [P { 1, 2 }];`).
- **Printing an open array of structs** no longer fails at codegen.
- **Nested `func` declarations** are rejected at sema with a clear message
  (functions are top-level only).
- **Missing source file** produces a clear CLI error instead of a crash.

## [0.1.0] — 2026-09-30

First working end-to-end pipeline: source → native binary through LLVM.

### Added
- **Type system** — `int`, `float`, `bool`, `string`, structs.
- **Epoch-based arena memory** — O(1) rollback, escape analysis, no GC.
- **Arrays & slices** — fixed-size (by value) and open (arena-allocated) with
  `new` and runtime bounds checks.
- **Reference parameters** (basic).
- **Multi-file `import`** with cycle detection.
- **`hot` scope marker** (attribute only; no L1 optimizations yet).
- **Go CLI** — `build`, `run`, `selftest`, `bench`, `clean` orchestration.
- **LLVM backend** — IR generation, `llc`, `clang` + runtime linking.

