# Link trusted native project inputs

Projects can pass relocatable objects and regular static archives to the
native platform linker:

    [build]
    entry = "src/main.aev"
    link_files = ["native/adapter.o", "native/libcalcs.a"]

Build inputs before invoking Aevix, using the matching platform/architecture.
The CLI checks file format, resolves paths inside the project, and passes
the inputs in order after the generated object and runtime. It does not
accept arbitrary linker arguments, thin archives or shared libraries in
this setting. It never interprets the list in explicit source-file mode.
Use only native modules you trust: they run with the process's privileges.
A failure does not replace a previously published output binary.

## Call an exported C function

Declare the matching signature in the same project manifest:

    [native]
    calib_mv = "i32(i32, i32, i32)"

Compile a C object or archive that exports
`int32_t calib_mv(int32_t sample, int32_t gain_ppm, int32_t offset_mv)` and
list that artifact under `[build].link_files`. A project source can then use
`calib_mv(2048, 1000000, 0)`. Project-mode `aevix check` checks the Aevix
calls against the manifest; `aevix build`, `run` and `test` also link the
artifact. An explicit source file does not use this project manifest. The
linker resolves symbols but cannot verify that the C implementation uses
the declared types.

A missing object or archive reports the manifest path before compilation.
If an input is present but does not provide a symbol, look for the native
linker's symbol name; check that the export name is exact and that an archive
provider comes after its consumer in the list.

See [the scalar ABI contract](native-scalar-abi.md) for supported types and
[the calibration example](../examples/aevix-calibration/README.md) for a
runnable project.
