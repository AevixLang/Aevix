# Explicit numeric conversions

`to_i8`, `to_i16`, `to_i32`, `to_u16`, `to_u32`, and `to_u64`
convert a single numeric input to the requested width. A constant integer known
to be out of range is rejected at compile time. For other values, an invalid
integer result prints `numeric conversion out of range` to standard error and
exits with status 1. Signed-negative values do not wrap into unsigned targets.
Floating input is truncated toward zero, then checked for representability; NaN
and infinities are invalid.

`to_f32` and `to_f64` use the corresponding LLVM floating-point conversion;
rounding and overflow follow the platform's IEEE format. The existing
`to_u8` and `to_i64` preserve their integer-only bit-cast/narrowing behavior
for nonconstant integers. The existing `to_int` and `to_float` also still
accept strings and are unchanged.
