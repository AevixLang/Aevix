# Aevix family source interface prototype

The prototype calls an Aevix function from a typed JSON call profile. It is a
source-level interface. The native Aevix compiler compiles the generated caller
and the imported module together.

## Run the example

From the compiler checkout after running `python3 bootstrap.py`:

```sh
cd tools
go run ./cmd/aevix-family -aevix ../aevix \
  -contract examples/family/scoring.interface \
  -module examples/family/scoring.aev \
  -input examples/family/scoring.call
```

With a signed Aevix installation, run `aevix-family -aevix aevix` with the
same interface, module and input paths. The selected CLI's own installation
supplies the native frontend, including when `aevix` is a launcher symlink.

The program prints `42` and `true` on separate lines after the Aevix build log.
The profile supplies the value `{ "points": 40, "accepted": true }` and the
increment `2`. The native module returns a new `Score` value. The caller
prints its fields in interface declaration order.

## Version 1

The [interface](../tools/examples/family/scoring.interface) contains `version`,
an optional `records` array, and a single `function` with its `name`,
`parameters` and `result`. Bindings in `fields` and `parameters` carry a
`name` and a `type`. Parameter order, record field order, names and types must
match the native declarations exactly. For a zero-argument call, use empty
arrays for `parameters` and `arguments`.

The [call profile](../tools/examples/family/scoring.call) contains
`interface_version` and an ordered `arguments` array. It uses exact JSON
booleans and decimal integer literals with the range of
`i8/i16/i32/i64/u8/u16/u32/u64`. A record is a JSON object with all its declared
fields and no extra ones. Fields can occur in any order. Records are flat.
Scalar arguments and records cross the boundary by value. Boundary version 1
has no string, `ref`, array, slice, pointer or arena type. The native module
retains the full Aevix language in its implementation. Run only trusted native
modules because the command compiles and executes them.

The frontend compares declarations in native AST schema 8 before execution.
Generated variable types and literals go through normal Aevix semantic
analysis. Interface or call version errors have code `E_VERSION`, shape and
value mismatches use `E_CONTRACT` or `E_TYPE`, and native signature mismatches
use `E_NATIVE_CONTRACT`. The tool reports a JSON path or native line and column
when available.

## Version 2: read-only byte buffer

The [checksum contract](../tools/examples/family/checksum.interface) accepts
one `u8[]` parameter with `mode: "borrowed_readonly"` and returns an `i64`.
The corresponding [call](../tools/examples/family/checksum.call) uses
`interface_version: 2` and supplies one JSON array of 0 to 4,096 decimal bytes.
The caller owns the buffer inside an `epoch`; no reference escapes the call
and the native function may only read individual bytes. This is a separate
source profile, not a C ABI or a general lifetime checker.

```sh
cd tools
go run ./cmd/aevix-family -aevix ../aevix \
  -contract examples/family/checksum.interface \
  -module examples/family/checksum.aev \
  -input examples/family/checksum.call
```

The example prints `256`. The current proof accepts a single
`family_buffer_`-prefixed function with an i64 accumulator, an i32 index,
and a canonical loop from zero to the byte count. The loop can update the
accumulator with scalar values and copied bytes at that index, then must
increment the index once. It returns the accumulator. Other AST shapes,
imports, aliases, writes and calls beyond the checked scalar builtins fail
closed with `E_BORROW`, before native execution.

Version 2 snapshots bounded UTF-8 module source. The generated bridge is
self-contained and contains that exact verified function text after line
ending normalization, so later edits to the module at its original path
cannot change the already emitted program. Recovery still requires the
matching module contents and full canonical bridge; both `-emit` and
`-recover` run normal semantic checks. The version 1 contract and generated
source remain unchanged.

## Generate or recover the call

Add `-emit` to the example command to print the generated Aevix source after
`aevix check` accepts it. Save that source as a file, then pass
`-recover <file.aev>` in place of `-input …` and `-emit` to recover the JSON
call profile. Use the same interface and module path. Recovery requires the
canonical source, with LF or CRLF line endings, and verifies the entire
program by re-emitting it. The returned JSON represents the same typed values,
with canonical field order and formatting. General Aevix source, comments
added to generated source, and edited code are outside the recovery format.

Independently compiled ABI and general source translation remain separate work.

## Format a call profile

From `tools/`, validate a call against its interface and print canonical JSON:

```sh
go run ./cmd/aevix-family -contract examples/family/scoring.interface \
  -input examples/family/scoring.call -format
```

The formatter preserves argument order and typed values, sorts record keys by
name, normalizes signed negative zero to zero, and writes two-space-indented JSON
with a final newline. Applying it twice produces identical bytes. It needs
only the interface and call files. Use `-emit` with the native module to check
that its declarations match and to see the generated caller.

## Machine-readable diagnostics

Build the binary from `tools/` with `go build -o ../backend/build/aevix-family ./cmd/aevix-family`.
Invoke that binary with `-diagnostics=json` before the other options. The `go run` wrapper can append its own exit-status text to standard error. On failure the command
writes one JSON object to standard error. Schema version 1 requires
`schema_version`, `code` and `message`. When known, `file` names the input,
`pointer` identifies a value using a JSON Pointer fragment such as
`#/arguments/0/accepted`, `byte_offset` is a one-based byte position in
malformed JSON, and `line` with `column` gives a one-based native source
position (columns count bytes). Consumers should branch on `code`.
Unstructured child diagnostics are included in `message` for review.
Ordinary output still goes to standard output. The default diagnostic format
remains human-readable text.
