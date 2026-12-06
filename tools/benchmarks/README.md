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

## SOS baseline

Add `--compare-sos` to either runtime workload. It builds the same Aevix
source twice in a temporary directory, with only `--sos` differing; the
object cache is disabled. Every warmup and measurement must have the same
successful exit status, stdout and stderr as the C reference and as earlier
runs. The result includes a one-off build measurement per Aevix variant,
separately from fresh-process runtime samples. That single build time is
context, not a statistically meaningful compilation benchmark.

```sh
python3 tools/benchmarks/runtime.py --aevix ./aevix --compare-sos --repeats 7
python3 tools/benchmarks/runtime.py --aevix ./aevix --compare-sos --workload arena --repeats 7
```

These are baseline workloads, not evidence that the optimizer recognized a
particular pattern. Report IR changes and the actual workloads benefited
before drawing conclusions about SOS.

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

Pass `--report-sos /path/to/sos/aevix-report` alongside `--report` to compare
two separately compiled executables from the same Report source. Use the same
release mode and toolchain for both, adding only `--sos` to the second build.
The two Aevix executables must also agree on a malformed-row diagnostic and exit
status. Report is a file-processing workload; the scratch benchmark is useful
to isolate the optimization, but it does not predict Report throughput.

## SOS IR evidence

```sh
python3 tools/benchmarks/sos_ir.py --aevix ./aevix --artifacts ./sos-ir-sample
```

The same native-input fixture runs with and without SOS, using the normal O2
pipeline with no PGO. It checks a Python checksum oracle and both boundary
successes and runtime errors before reporting paired native timings. It
preserves the two raw and optimized IR files per build when asked and reports
bounds-failure calls, stack allocations and loop metadata in named functions.
The deadline for a build or boundary smoke run is two minutes. Treat counts
as structural evidence, not proof of speedup: LLVM may eliminate a bound
check in both builds independently of SOS. Do not compare timings between
physical hardware and emulated containers.

Use `--workload scratch` to isolate the cost of a small arena allocation in
a loop with a lexical epoch. A closed-form checksum verifies that previously
written scratch cells never leak into a later epoch. The report counts
arena allocation calls in both IR stages and still verifies runtime bounds
failures. Measure on an idle machine, run multiple sessions, and report when
the difference is within run-to-run noise.

Each sample includes per-child CPU time (`cpu_ms`: user plus system) as
well as wall time. Compare both: scheduling and concurrent load can create
wall-time differences even for byte-identical executables. CPU time does not
by itself control for CPU frequency, I/O waits, or filesystem caching.
