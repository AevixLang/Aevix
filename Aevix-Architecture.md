# AEVIX SYSTEM ARCHITECTURE

This document outlines the internal design and technical implementation of the Aevix compiler pipeline.

---

## System Overview

Aevix employs a multi-stage, multi-language pipeline to balance rapid prototyping of language features with extreme backend performance.

**High-Level Data Flow:**
`Source (.aev)` → `Frontend (C++)` → `AST (JSON v7)` → `Sema (C++)` → `Codegen (C++/LLVM)` → `LLVM IR` → `Machine Code`

---

## Component Breakdown

### 1. The Frontend (C++20)

The frontend transforms human-readable source into a typed JSON AST.

- **Lexer**: Hand-written tokenizer (`frontend/cpp/lexer.hpp`) supporting all keywords, operators, and literals.
- **Parser**: Recursive descent parser (`frontend/cpp/parser.hpp`) producing a variant-based AST (`ast.hpp`).
- **Import resolver**: Recursive module loading with cycle detection, `AEVIX_PATH` support, and `aevix.lock` package resolution (`importer.hpp`).
- **JSON serializer**: Outputs `ast.json` with `SCHEMA_VERSION = 7` (`json_out.hpp`). Calls with explicit `ref` markers carry an optional `explicit_ref_args` array of increasing, zero-based indices. Unmarked calls omit it. Use matching frontend and semantic checker versions when compiling source with this syntax.

The Go CLI invokes the native frontend directly. Python is used by bootstrap and tests. The standalone frontend accepts `--parse-only` for inspecting unresolved syntax trees.

### 2. Static Analysis (Sema)

The semantic analyzer validates the AST before code generation.

- **Type checking**: Width-aware comparisons, operator type validation, fixed-width conversion rules.
- **Scope checking**: Variable/function lookup by ID, redeclaration rejection.
- **Epoch escape analysis**: Prevents arena-allocated values from outliving their epoch.
- **Reference parameter validation**: Lvalue requirement, aliasing rejection, single-mutable-ref rule.
- **Return statement checks**: Arena-linked values rejected from epoch exit.
- **Assignment compatibility**: Type mismatch detection, compound assignment validation.

### 3. The Backend (C++ & LLVM)

The backend transforms the validated AST into LLVM IR.

- **JSON reader**: Deserializes the AST into C++ internal representation (`json_reader.cpp`).
- **Code generator**: Uses LLVM IRBuilder to emit optimized IR for all AST nodes (`codegen.cpp`).
- **Runtime**: C library (`aevix_runtime.c`) providing arena allocation, epoch save/restore, bounds checking, I/O, string operations, and builtins.
- **Width-aware codegen**: Generates type-width-appropriate instructions for fixed-width types (i8–u64, f32/f64).

### 4. The Tooling (Go)

A high-level orchestration layer managing the developer experience.

- **CLI**: Single binary (`aevix`) wrapping the full pipeline: frontend → sema → codegen → opt -O2 → llc → clang.
- **Test runner**: Executes the integration test suite with parallel execution and pretty output.
- **Build pipeline**: Manages invocation of the C++ frontend, sema, backend, and linker.

---

## Development Cycle

### Standard Build Pipeline
1. **Parsing**: `aevix-frontend input.aev` → `ast.json`
2. **Analysis**: `aevix-sema ast.json` → validated AST
3. **Generation**: `aevix-backend ast.json` → `output.ll`
4. **Optimization**: `opt -passes=default<O2> output.ll -o output.opt.ll`
5. **Assembly**: `llc output.opt.ll -o output.o`
6. **Linking**: `clang output.o runtime.o -o program`

### Rapid Prototyping Flow
When adding a new language feature:
`Update grammar/lexer` → `Add AST node` → `Implement sema check` → `Implement LLVM codegen` → `Verify with aevix selftest`.

---

## Roadmap & Technical Debt

- [ ] **Full escape analysis**: Param-level escape checking for epochs.
- [x] **Hot region optimization**: `hot` function attribute, loop vectorize/unroll
  metadata, 64-byte aligned slots, hot allocation prefetch, `opt -O2` pipeline
  stage that consumes them (loops vectorize); `epoch` rejected inside.
- [x] **Scoped SOS transformations**: Known counted-loop invariants,
  reusable epoch-local scratch and capped Boolean context variants.
  [Supported patterns and measurement](docs/SOS.md).
- [ ] **General context polymorphism**: Variants beyond a bounded scalar
  subset; not a type-system or overload-resolution feature today.
- [ ] **General proof-carrying safety**: Whole-program invariants are not
  inferred; the local proofs only cover recognized AST patterns.
- [ ] **Namespace support**: Module-scoped names instead of flat global merge.
- [ ] **Named struct literals**: `Point { x: 1, y: 2 }` syntax.
- [ ] **AST interface**: Evaluate Protobuf as JSON replacement for large files.

---

## Technical Specifications

| Component | Technology | Role |
| :--- | :--- | :--- |
| Frontend | C++20 | Lexing, parsing, AST generation |
| Intermediate | JSON (schema v7) | Frontend ↔ Backend bridge |
| Static Analysis | C++17 | Type/scope/escape validation |
| Code Generation | C++17 + LLVM | IR generation |
| Runtime | C | Arena, epochs, builtins, I/O |
| Orchestration | Go | CLI & test runner |
