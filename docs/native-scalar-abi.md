# Native scalar ABI contract

Aevix can call a separately built C function using the platform's default C
calling convention. A trusted compiler driver supplies the same explicit
sidecar to semantic analysis and code generation. It is not part of the AST
or source syntax. Example sidecar:

    {
      "score": { "params": ["i32", "f64"], "result": "i64" },
      "reset_score": { "params": [], "result": "void" }
    }

Aevix sees the function names directly: score(7, 0.5) and reset_score().
They must match the C declarations exactly: C's int32_t, uint32_t,
int64_t, uint64_t, float, and double correspond to i32, u32, i64, u64,
f32, and f64. The platform linker does not verify parameter types. Use only a
trusted native object and verify its C prototypes. The compiler does not add
pointer, narrow-integer or boolean ABI attributes implicitly.

Arguments in Aevix must have the declared width, category, and signedness.
The established aliases int and float correspond to i32 and f64. A bare
integer literal has type int and is range-checked; use a typed binding or an
explicit conversion for other integer widths. To pass an f32, use an f32
binding or the explicit conversion. A void call is a statement, not a value.
Native names cannot override a builtin, reserved linker/runtime symbol, or
an Aevix top-level binding, function, struct or enum.

The sidecar accepts only a JSON object with up to 64 symbols and 16 ordered
arguments per function, up to 64 KiB. Keys must be unique. For direct use of
the compiler tools, pass --native-signatures PATH after the optional
source-filename argument. Without the option, no C declarations are visible.

This contract does not cover pointers, references, array/string/struct
passing, variadic functions, callbacks, ABI attributes, C++ overloads or
unwinding across the language boundary. It was designed for tested macOS
ARM64 and Linux x86-64 project builds, not for FFI portability to untested
platforms.
