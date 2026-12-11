# Aevix

🌍 Languages: **English** · [Русский](docs/ru/README.ru.md)

**Aevix** is a high-performance systems programming language designed to deliver C/C++-level speed with stronger safety guarantees.

## Philosophy

Aevix aims to push beyond existing languages by combining:

- **Maximum performance** — AOT compilation via LLVM, zero-cost abstractions
- **Memory safety** — Without garbage collection or borrow checker complexity
- **Developer control** — Explicit memory management when needed, safety by default

## Key Features

### Implemented
- **Static type system** — int, float, bool, string, fixed-width types (i8–u64, f32/f64), structs, enums
- **Arena-based memory (Epochs)** — checkpoint rollback, no GC, no borrow checker
- **Reference parameters** — `ref` with aliasing and escape safety checks
- **Arrays & slices** — fixed-size arrays (by value) and open slices (arena-allocated)
- **String builtins** — split, join, trim, upper, lower, contains, replace, startswith, endswith, char_at, str_hash
- **Language ergonomics** — f-string interpolation (`f"x={x}"`), `%` remainder, `match` statement and expression with exhaustive enum checking
- **Standard library** — `std:text`, `std:io`, `std:math`, `std:collections` (slice helpers, hash maps/sets) shipped with the toolchain via `import "std:";`
- **Hot regions** — `hot { }` marks a critical path: `hot` function attribute,
  loop vectorize/unroll metadata, cache-line aligned locals, allocation
  prefetch (`epoch` is rejected inside)
- **Multi-file imports** — with cycle detection, import aliases/namespaces
  (`import "mod" as mod;`), and package support
- **Package manager** — `aevix-pm` maintains `aevix.toml` / `aevix.lock`; the
  compiler resolves `package:module` imports against the lock. Supports local
  `path` and remote `git` dependencies, semver ranges, pinned commits,
  `install`, `update`, `vendor`, `tree` and `why`
- **C++ frontend** — handwritten lexer and recursive-descent parser

### Self-Optimizing Semantics
- Use `aevix build --sos` to enable conservative compiler transformations.
- Use `aevix build --sos-report` to see which decisions the compiler made.
- See the [SOS guide](docs/SOS.md) for the supported patterns, fallbacks and
  how to reproduce correctness and performance checks.

### Known boundaries
- Collections are monomorphic (`int`/`string` variants); general-purpose generics are not supported.
- Remote packages come from git tags and HTTP registries; installs verify checksums.
- Functions are top-level only (no closures). This is a deliberate language rule.

## Documentation

### 📘 Language Documentation
*For those writing code in Aevix.*
- [Aevix Manifest](Aevix-Manifest.md) — The vision, core pillars, and high-level goals.
- [Versioned Language Reference](docs/language/README.md) — Choose the detailed reference for your compiler version.
- [Language Syntax](Syntax.md) — Quick syntax and usage guide.

### 🛠 Compiler Documentation
*For those contributing to the Aevix toolchain.*
- [System Architecture](Aevix-Architecture.md) — Technical breakdown of the C++/Go pipeline.

## Project Architecture

```text
aevix/
├── frontend/
│   ├── cpp/             # native lexer, parser, imports, and AST writer
│   └── tests/           # compiler tests and golden programs
├── backend/
│   ├── sema/
│   │   └── sema.cpp     # Static analysis (types, scopes, epoch escape)
│   ├── src/
│   │   ├── codegen.cpp  # LLVM IR generation
│   │   ├── json_reader.cpp  # AST deserialization
│   │   └── aevix_runtime.c  # Arena allocator, I/O, builtins
│   └── build/           # aevix-backend, aevix-sema, runtime.o
├── tools/
│   └── cmd/aevix/main.go   # Go CLI orchestrating the pipeline
└── examples/            # quick start and package examples
```

## Compiler Pipeline

```text
main.aev ──► [frontend: C++] ──► ast.json (schema v9)
     ──► [sema: C++] ──► static analysis (types, scopes, epoch safety)
     ──► [backend: C++ + LLVM] ──► output.ll (LLVM IR)
     ──► [opt -O2] ──► output.opt.ll (optimized IR, consumes `hot` metadata)
     ──► [llc] ──► output.o
     ──► [clang + runtime.o] ──► program (executable)
```

## Install and build with Aevix

Install [Aevix 0.16.0](https://github.com/AevixLang/AevixLanguage/releases/tag/v0.16.0)
on macOS ARM64 or Ubuntu 24.04 x86-64 without sudo. The command checks the
pinned release's launcher checksum; the launcher then verifies signed
components and only downloads LLVM when the compatible component is missing.

```sh
(
  set -e
  base=https://github.com/AevixLang/AevixLanguage/releases/download/v0.16.0
  temp=$(mktemp -d)
  trap 'rm -rf "$temp"' EXIT
  curl -fsSL --proto '=https' --proto-redir '=https' "$base/install-aevix.sh" -o "$temp/install.sh"
  curl -fsSL --proto '=https' --proto-redir '=https' "$base/install-aevix.sh.sha256" -o "$temp/sha256"
  read -r expected _ < "$temp/sha256"
  if command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum "$temp/install.sh")
  else
    actual=$(shasum -a 256 "$temp/install.sh")
  fi
  test "${actual%% *}" = "$expected" || { echo 'Aevix installer checksum mismatch' >&2; exit 1; }
  sh "$temp/install.sh" --user
)
```

Add `~/.local/bin` to PATH if needed, then run `aevix --version` and `aevix doctor`. The bundle does not replace your OS SDK or system linker. See [installation options](docs/install.md) and [distribution details](docs/distribution.md).

- [Toolchain versioning](docs/toolchain-versioning.md) covers exact versions, project pins, updates and rollback.
- [Project commands](docs/project-cli.md) cover creating a project, choosing a build profile, and checking code.
- [Locked and offline packages](docs/packages-locked.md) describe how to reproduce an installation without changing its lock.
- [Aevix Join](examples/aevix-join/README.md) streams large TSV tables into an atomic output file.
- [Aevix Report](examples/aevix-report/README.md) combines a pinned library, bounded TSV streams, and JSON configuration and output.
- [JSON diagnostics](docs/cli-json-diagnostics.md) define the editor-facing format and its source-location limits.
- [Typed JSON](docs/stdlib-json.md) describes spans, scalar conversion and output.

## Getting Started

### Prerequisites
- CMake 3.16+, a C++20 compiler for the frontend, and a C++17 compiler for the backend and semantic checker
- LLVM development files and tools (`llvm-config`, `opt`, `llc`), and Clang for linking. Put the tool binaries on `PATH`.
- The `nlohmann/json.hpp` header for the backend and semantic checker (`nlohmann-json` in Homebrew).
- Go 1.25+
- Python 3.8+ with `venv` and pip (bootstrap and tests)

### Setup
Run bootstrap to create the Python virtual environment, build the native frontend, semantic checker, backend and runtime, and compile both Go commands. Compilation uses the native frontend and does not require the Python environment.

```bash
python3 bootstrap.py
```

### Using the Compiler
Once bootstrapped, you can use the `aevix` CLI to build and run your programs:

```bash
# Build a program
./aevix build examples/quick_start.aev

# Build and run a program (prints 42)
./aevix run examples/quick_start.aev

# Build, run, and forward program arguments (argc()/arg(i))
./aevix run examples/quick_start.aev alpha beta

# Run the full integration test suite
./aevix selftest

# Clean artifacts
./aevix clean
```
*On Windows, use `aevix.exe` instead of `./aevix`.*

`./aevix check examples/quick_start.aev` checks parsing, imports, types and memory rules. It runs the frontend and semantic checker, uses a temporary AST, and stops before code generation. Success is silent and returns 0. A rejected program reports its diagnostic and returns 1.

### Build a project

The project CLI searches the current directory and its parents for
`aevix.toml`. A project without `[build]` uses `main.aev` by default.
Example manifest sections:

```toml
[build]
entry = "main.aev"

[test]
files = ["tests/smoke.aev"]
```

From the project directory, with Aevix on `PATH`:

```sh
aevix-pm install
aevix test
aevix build -o ./my-program
aevix run -- first-argument
```

Build and test do not fetch dependencies implicitly. To migrate a registry
lock entry without a checksum, re-add the dependency from the trusted
registry at the same intended version and review the new lockfile before
committing it. Existing single-file commands such as `aevix run file.aev`
still work; diagnostics and verbose compiler progress go to stderr so run
stdout can be piped into other tools.

Try the [streaming TSV ledger](examples/ledger-stream/README.md) or
[JSON configuration checker](examples/json-config-check/README.md). File
streams provide bounded line reads and explicit EOF/error/limit status
(`file_open`, `file_next`, `file_status`, `file_close`).
`file_create` and `file_put` write exact bytes, and `stderr_line` publishes
a diagnostic. Close handles explicitly, and consume each returned line
inside an epoch to reclaim the temporary string. The original `read` is a
whole-file convenience API; `std:json` offers [bounded syntax validation](docs/stdlib-json.md),
not deserialization or schema validation.

[Release candidate checklist](docs/0.9-roadmap.md) ·
[Runtime benchmark](tools/benchmarks/README.md)

### Profile-guided optimization

Use `./aevix build example.aev --profile-generate` to build an instrumented
program. Run the executable at the path printed by the build with
`LLVM_PROFILE_FILE="$PWD/example.profraw"`. Then run
`llvm-profdata merge example.profraw -o example.profdata` and rebuild with
`./aevix build example.aev --profile example.profdata`. Use the same compiler,
LLVM toolchain and source for both builds. Instrumentation requires Clang with
its profiling runtime next to `opt`. This workflow was verified with LLVM
23.1.0 on macOS ARM64. Profile guidance is independent of [SOS](docs/SOS.md).

### Global install
On Unix, run `python3 bootstrap.py --install-cli` to create CLI links in
`~/.local/bin`. Add that directory to `PATH` if needed. The CLI locates the
compiler checkout from its own path, and relative source and program file
paths resolve against your current working directory.

```bash
aevix run ~/somewhere/else/prog.aev   # works from anywhere
```

### Example
```aev
let x = 10;
let y = 20;
let z = x + y;
let w = z * 2;
let n = -w;

hot {
    let t = n + 1;
    print t;
}
```

Program arguments, stdin and file I/O work out of the box:

```aev
hot {
    let who = input();                       // a line from stdin
    if (len(who) == 0) { who = "world"; }    // "" at EOF
    let msg = "hello, " + who + "!";
    write("out.txt", msg);
    print read("out.txt");
}
```

## Language family prototype

The experimental `aevix-family` tool validates a typed call against a versioned interface, then generates and runs a call to a native Aevix module. See the [source bridge guide](docs/Aevix-Family.md).

## License

This project is licensed under the Apache License 2.0 - see the [LICENSE](LICENSE) file for details.

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.

1. Fork the repository
2. Create your feature branch (`git checkout -b feature/amazing-feature`)
3. Commit your changes (`git commit -m 'Add some amazing feature'`)
4. Push to the branch (`git push origin feature/amazing-feature`)
5. Open a Pull Request

## Status

🚧 Alpha — Under active development. Not yet production-ready. Frontend and backend pipeline currently working end-to-end.

### Known limitations
- `func` declarations are allowed only at the top level of a file.
- `import` is top-level only. Without `as`, imported declarations merge globally; `import "mod" as mod;` scopes them behind the alias (`mod.fn()`, `mod.Type`, `mod.Color.red`).
- Package imports (`name:module`) resolve against a project `aevix.lock` authored by `aevix-pm`. Local `path`, remote `git` and HTTP registry dependencies are supported.
- Collections are monomorphic (`int`/`string` variants); general-purpose generics are not supported.
- The arena grows on demand. An epoch restores the saved allocation point and releases mappings opened after it.
- `hot` accelerates loops (cache-line aligned slots, vectorize/unroll
  metadata consumed by the pipeline's `opt -O2` stage, allocation prefetch)
  but register allocation inside it is still left to LLVM.
- SOS can elide selected bounds checks, reuse short-lived stack scratch and
  specialize small scalar functions. General contextual polymorphism and
  whole-program lifetime proofs remain research directions.

## Acknowledgments

- LLVM for the powerful backend infrastructure
- The open-source community for inspiration
