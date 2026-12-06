# Self-Optimizing Semantics

```sh
aevix build --sos
aevix build --sos-report
```

SOS is opt-in. It changes how eligible code is lowered, not the program's
output, exit status, resource cleanup, or defined diagnostics. A build report
describes the compiler's decisions before LLVM; it is not a prediction of
runtime speed. See the [report schema](SOS-report.md).

| Rule | When the compiler applies it | Normal fallback |
| --- | --- | --- |
| Bounds proof | A counted hot loop with a local int counter, constant bound and step, and an eligible indexed fixed array | Ordinary index checks remain |
| Stack scratch | An eligible small integer slice declared immediately inside an epoch in a loop; only direct indexed uses, no escape or shadowing | Ordinary arena allocation and cleanup |
| Literal context | Direct calls to a small eligible scalar function whose arms are selected by a literal Boolean | The original function and dynamic selector |
| LLVM loop hints | A simple statically counted shape, or explicit `hot` | LLVM's regular cost model |

The stack optimization reuses a slot within a single function activation.
It still zeroes the slice on each execution and keeps epoch and defer cleanup.
The extra scratch payload is capped at 4096 bytes per activation. The context
optimization emits at most two variants per eligible function and eight per
module. These restrictions are intentional: aliasing, general lifetimes,
and unrestricted contextual polymorphism are not proven by SOS.

## Reproduce the checks

Use the same compiler, LLVM toolchain and data in both modes. Keep compilation
timing separate from fresh-process wall time and peak RSS.

```sh
python3 tools/benchmarks/sos_ir.py --aevix ./aevix --artifacts ./sos-ir
python3 tools/benchmarks/sos_ir.py --aevix ./aevix --workload scratch
python3 tools/benchmarks/sos_stream.py --aevix ./aevix
python3 tools/benchmarks/sos_projects.py --aevix ./aevix --aevix-pm ./aevix-pm
```

The benchmark first checks outputs or an independent oracle and compares error
paths where applicable. Then it records repeated samples; the stream fixture
also checks the arena call in raw and optimized LLVM IR. If LLVM already
eliminates the same work, or timings have no repeatable direction, do not
infer a speedup. Profile-guided optimization is a separate experiment.
