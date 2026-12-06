# Inspect the SOS decisions for a build

```sh
aevix build --sos-report
aevix build src/main.aev --sos-report
```

The option enables SOS and requests one line on stderr after successful
backend generation. The line begins with `AEVIX_SOS_REPORT ` followed by a
JSON object with `schema: 1`. The report does not include source files,
identifiers, or runtime output. It does not change `aevix check --format json`.
A later toolchain or linker step can still fail: the line is not a build
success marker. Partial and debug builds do not accept this option.

- `hot_bounds_elided`: dynamic index-check sites elided by SOS before LLVM.
- `loop_hints_injected`: additional non-`hot` loops annotated for LLVM, not a
  count of loops LLVM actually vectorized. Automatic hints are limited to
  a simple counted shape with at least four iterations. I/O, calls and
  unproven loops leave LLVM in charge unless the programmer uses `hot`.
- `epoch_scratch_sites`, `epoch_scratch_bytes`: reusable stack declarations
  and their total payload across emitted sites, not per-process memory use.
- `context_variants`, `context_specialized_calls`: private specialized
  functions and static call sites that use them.
- `fallbacks`: counts for unproven loops/epochs, shadowed scratch bindings,
  frame/variant budgets, and dynamic selectors on eligible functions. These
  are conservative decisions, not compiler errors or a list of all missed
  opportunities.

The report counts compiler decisions, not runtime executions or final machine
instructions. LLVM may already eliminate the same work without SOS or may
optimize further. Compare both optimized IR and repeated end-to-end runs
before interpreting a timing difference. With the installed object cache,
the backend still runs before lookup, so the report is available on hits.
