# Aevix

🌍 Languages: **English** · [Русский](docs/ru/README.ru.md)

**Aevix** is a high-performance systems programming language designed to deliver C/C++-level speed with stronger safety guarantees.

## Philosophy

Aevix aims to push beyond existing languages by combining:

- **Maximum performance** — AOT compilation via LLVM, zero-cost abstractions
- **Memory safety** — Without garbage collection or borrow checker complexity
- **Developer control** — Explicit memory management when needed, safety by default

## Key Features

### Implemented (v0.5.0)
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

### Roadmap
- **Self-Optimizing Semantics (SOS)** — Compiler-driven SIMD and stack promotion
- **Context Polymorphism** — Function codegen adapts to calling context
- **Proof-Carrying Safety** — Compile-time invariant proofs to strip runtime checks

### Known boundaries
- Collections are monomorphic (`int`/`string` variants); generics are not in 0.3.
- Remote packages come from git tags and HTTP registries; installs verify checksums.
- Functions are top-level only (no closures). This is a deliberate language rule.

## Documentation

### 📘 Language Documentation
*For those writing code in Aevix.*
- [Aevix Manifest](Aevix-Manifest.md) — The vision, core pillars, and high-level goals.
- [Language Syntax](Syntax.md) — Complete grammar, type system, and usage guide.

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
main.aev ──► [frontend: C++] ──► ast.json (schema v6)
     ──► [sema: C++] ──► static analysis (types, scopes, epoch safety)
     ──► [backend: C++ + LLVM] ──► output.ll (LLVM IR)
     ──► [opt -O2] ──► output.opt.ll (optimized IR, consumes `hot` metadata)
     ──► [llc] ──► output.o
     ──► [clang + runtime.o] ──► program (executable)
```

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

### Profile-guided optimization

Use `./aevix build example.aev --profile-generate` to build an instrumented
program. Run the executable at the path printed by the build with
`LLVM_PROFILE_FILE="$PWD/example.profraw"`. Then run
`llvm-profdata merge example.profraw -o example.profdata` and rebuild with
`./aevix build example.aev --profile example.profdata`. Use the same compiler,
LLVM toolchain and source for both builds. Instrumentation requires Clang with
its profiling runtime next to `opt`. This workflow was verified with LLVM
23.1.0 on macOS ARM64. `--sos` independently enables SOS hints.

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
- Collections are monomorphic (`int`/`string` variants); generics are not in 0.3.
- The arena grows on demand. An epoch restores the saved allocation point and releases mappings opened after it.
- `hot` accelerates loops (cache-line aligned slots, vectorize/unroll
  metadata consumed by the pipeline's `opt -O2` stage, allocation prefetch)
  but register allocation inside it is still left to LLVM.
- Experimental SOS includes LLVM loop hints and selected allocation optimizations. Context polymorphism remains planned.

## Acknowledgments

- LLVM for the powerful backend infrastructure
- The open-source community for inspiration
