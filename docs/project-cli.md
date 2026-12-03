# Create and build a project

```sh
aevix new sample_app
cd sample_app
aevix check
aevix test
aevix run
aevix build
```

The scaffold creates a manifest, source, smoke test, and README. Project names
start with an ASCII letter and use letters, numbers, and underscores. The
command does not overwrite an existing path. Run the manifest commands from
the root or any subdirectory under it. Single-file commands still accept
an explicit source file.

A manifest build puts its durable executable in `.aevix/release/program`
(`program.exe` on Windows, where the toolchain is available). To choose a path,
pass `-o path/to/program`; an explicit output path is relative to the calling
directory. An incomplete build does not replace a previously built executable.

`aevix build --mode debug` uses the unoptimized LLVM IR pipeline and writes to
`.aevix/debug/program`. It does not yet provide source-level debug symbols.
`--mode release` is the default. Debug mode cannot be combined with SOS, PGO
or a single-stage build. Use `aevix run -- <args...>` for literal application
arguments, and see [JSON diagnostics](cli-json-diagnostics.md) for tooling.
