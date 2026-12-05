# Checked integer arithmetic

`std:math` provides `checked_add_i64(a, b)` and `checked_mul_i64(a, b)`.
Their result has `ok` and `value` fields. If the mathematical result is outside
the signed 64-bit range, `ok` is false and `value` is zero. These functions do
not terminate the process on overflow. They do not change the behavior of
ordinary addition, multiplication, or checked integer division.

```aevix
import "std:math" as math;
let total: i64 = 9223372036854775807;
let step: i64 = 1;
let sum = math.checked_add_i64(total, step);
if (!sum.ok) {
    stderr_line("total is outside i64");
    exit(2);
}
print sum.value;
```
