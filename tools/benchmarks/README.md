# Runtime comparison: Aevix vs C

Bootstrap the native toolchain, then use the same LLVM/Clang environment as
the build. On macOS keep Apple Clang ahead of Homebrew LLVM in PATH.

```sh
python3 tools/benchmarks/runtime.py --aevix ./aevix --iterations 20000000 --repeats 7
```

This compiles both implementations first, then runs the resulting binaries as
fresh processes. Both execute the same integer recurrence and sum, read the
iteration count at runtime, and must return identical output on every sample.
Aevix uses its normal LLVM O2 pipeline without SOS or PGO; C uses Clang
`-O2 -std=c11` by default. The script alternates run order, discards warmups
and records every measured wall time and peak RSS with their medians. Wall time
includes process startup and I/O but excludes compilation. Peak RSS is reported
in bytes on macOS and Linux, or null when unavailable.

The result describes this workload, build, and machine. It is not a claim about
overall C parity, and it is separate from the compiler-stage `aevix bench`.
For a stable comparison use a fixed input, an otherwise idle machine, and
repeat the entire measurement if spread between samples is high.

For the paired allocation workload:

```sh
python3 tools/benchmarks/runtime.py --aevix ./aevix --workload arena --iterations 3000 --width 4096
```

Each batch fills a temporary array and then sums it in an input-dependent
order. Aevix rolls back a scratch epoch; the C comparison uses `calloc/free`.
Those are different allocation strategies, so treat this as an end-to-end
comparison of the paired workloads, not a pure measurement of code generation.
