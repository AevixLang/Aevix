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

This setting is only the linker input stage. Declarations that let an Aevix
program call a compatible C function are a separate part of the interface.
