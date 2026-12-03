# AEVIX LANGUAGE MANIFEST (v0.5.0)

> **Vision:** To bridge the gap between high-level developer productivity and low-level hardware control, delivering deterministic, extreme-performance software without the cognitive overhead of manual memory safety proofs.

---

## 🎯 Primary Goals
The overarching objective of Aevix is to provide native performance and memory safety, while maintaining a developer experience that avoids the "borrow-checker struggle" found in modern systems languages.

## 🚀 Core Pillars (Key Features)

### 1. Self-Optimizing Semantics (SOS)
**The Concept:** The compiler treats the source code as a starting point, not a final instruction. It performs deep static analysis to rewrite logic on the fly.
- **Mechanism:** The compiler can promote bounded allocations to the stack and supply LLVM with loop optimization hints. Further escape analysis and optimization are ongoing.
- **Impact:** Reduce runtime costs where the compiler can prove or apply a valid optimization.

### 2. Hot-path Optimization
**The Concept:** Expose performance-sensitive regions to the optimizer.
- **Mechanism:** The `hot` region contributes alignment, prefetch and loop optimization hints where applicable.
- **Impact:** The effect depends on the program, optimizer and target. Cache residency and execution time remain hardware-dependent.

### 3. Multi-Temporal Memory Model (Epochs)
**The Concept:** Replacing complex lifetimes with a temporal "Epoch" system.
- **Mechanism:** Memory is allocated in "Epochs" (e.g., per-frame in a game engine). At the end of an epoch, the runtime rolls the arena back to the epoch checkpoint.
- **Impact:** Reclaims a group of allocations together without a per-object collection pass.

### 4. Contextual Polymorphism (Context Overloading)
**The Concept:** Machine code that adapts to its environment.
- **Mechanism:** The compiler generates different binary implementations of the same function depending on the call site (e.g., inlining for loops, adding atomic barriers for multithreading).
- **Impact:** Single source of truth, but perfectly tailored machine code for every scenario.

### 5. Declarative Safety (Proof-Carrying Safety)
**The Concept:** Moving safety from "runtime checks" to "compile-time proofs."
- **Mechanism:** Developers define invariants as logical conditions. The compiler mathematically proves these conditions are always true, allowing it to safely strip away boundary checks and null-pointer guards.
- **Impact:** Formal verification safety without the need for writing external proof scripts.

---

## 🛠 Technical Foundation
- **Backend:** LLVM for code generation and optimization. MLIR remains a possible future direction.
- **Paradigm:** Systems programming with explicit regions. Contextual polymorphism is a research direction.
- **Type System:** Static types and semantic checks. Dependent types are a research direction.
- **Memory Management:** Epoch-based arenas and linear allocators.

---

## Current Status (v0.5.0)

**Implemented:** Static type system (int, float, bool, string, fixed-width types, structs, enums), arena-based epochs with escape analysis, reference parameters, arrays/slices, string builtins and `str_hash`, f-strings, `%`, `match`, hot regions, multi-file imports with namespaces, a shipped standard library (`std:text`, `std:io`, `std:math`, `std:collections` with hash maps/sets), and a package manager with path and git dependencies.

**In progress:** Central package registry, language generics, full escape analysis for parameters.

**Roadmap:** SOS transformations, context polymorphism, proof-carrying safety.
