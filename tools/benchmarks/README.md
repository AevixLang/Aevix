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

## Streaming report comparison

Build the Aevix Report example once; pass its native executable (not the
Aevix CLI) to the benchmark. Verify the C reference independently with:

```sh
python3 tools/benchmarks/report.py --reference-only
```

Run paired measurements on an otherwise idle machine:

```sh
python3 tools/benchmarks/report.py --report /path/to/aevix-report \
  --sizes 1000 100000 1000000 --groups 64 --repeats 7 \
  --revision "$(git rev-parse HEAD)" --aevix-version "$(./aevix --version)"
```

Both implementations read the same generated TSV, produce first-seen-group
JSON, and must match an independently generated expected report byte for
byte on every warmup and sample. Rows vary while category count stays fixed;
compare per-process peak RSS across sizes rather than assuming it is constant.
The C program uses the same default bounds and parses the TSV, but applies
the default options as constants rather than parsing a JSON configuration.
This test measures file-mode startup, aggregation, and output, not arbitrary
configurations or a general language speed ratio.
