# Calling C from Aevix

**Edition: 0.13.0.**

[Русский](native-c.ru.md) · [Reference](README.md) · [Projects](modules.md)

A project can call a compiled C function through the platform's default C
calling convention. A declaration belongs in `aevix.toml`, not in an Aevix
`extern` statement. The name is available as an ordinary direct call in
the project; the manifest does not supply the implementation.

| Aevix | C prototype type |
| --- | --- |
| `i32` (alias `int`) | `int32_t` |
| `u32` | `uint32_t` |
| `i64` | `int64_t` |
| `u64` | `uint64_t` |
| `f32` | `float` |
| `f64` (alias `float`) | `double` |
| `void` | `void`, result only |

Write the canonical names in the manifest, not the source aliases:
`i32` and `f64`, not `int` and `float`. Keep width and signedness exact. Use a typed binding or an explicit
conversion for non-default numeric arguments. A void call is a statement.
The scalar contract does not cover pointers, `ref`, narrow integers,
booleans, strings, arrays, slices, records, enums, callbacks, varargs,
or C++ overloads or unwinding. The linker resolves symbol names, not
prototypes. Verify the prototype yourself and use only trusted native code.

## Runnable project

Copy [the example files](examples/native_c/) into a writable directory.
The [manifest](examples/native_c/aevix.toml) declares
`sample_score = "i64(i32, f64)"` under `[native]` and lists the archive
under `[build].link_files`. The [C implementation](examples/native_c/sample.c)
exports `int64_t sample_score(int32_t sample, double scale)`. The Aevix
[entry](examples/native_c/main.aev) calls it as `sample_score(20, 2.5)`.

Run these from that directory with the matching C toolchain:

```sh
aevix check --format json
cc -std=c17 -Wall -Wextra -Werror -c sample.c -o sample.o
ar rcs libsample.a sample.o
aevix run
```

The check can succeed before either native artifact exists. The run prints
[50](examples/native_c/expected.stdout). To link the relocatable object
directly, set `link_files = ["sample.o"]` instead; don't list both this
object and its containing archive. The tested project targets for this
contract are macOS ARM64 and Linux x86-64.

## Build and diagnostics

With an explicit source path, `aevix check main.aev --format json` does
not load the manifest, even when run from the project directory.
Use the no-source form to check the native call in this release.

Use project-mode `aevix build`, `run` or `test` for actual linking.
Link inputs must be regular project-relative `.o` or `.a` files. Paths
resolving outside the project (including through symlinks), duplicate
resolved files, thin archives, shared libraries and arbitrary linker
flags are not allowed in `link_files`. Compile for the same target as
the Aevix executable. Files are passed in manifest order; when one archive
provides symbols needed by another input, put the provider after the
consumer.

A missing object is reported as a native link input error. If the file
exists but the symbol is missing, check its exact C export and archive
order. A successful `check` or a successful link does not establish that
a mismatched C prototype is safe. See the [scalar ABI contract](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/native-scalar-abi.md)
and [native link inputs](https://github.com/AevixLang/Aevix/blob/v0.13.0/docs/project-native-linking.md) for tool-level details.
