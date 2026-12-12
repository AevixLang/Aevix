# Enums with data and exhaustive match

[Русская версия](tagged-enums.ru.md)

**Aevix 0.15 development reference.** This chapter covers tagged enums and matching. It is not a statement that 0.15 has been released.

## Shape and construction

```aev
enum Reading { Empty, Value(int), Text(string) }

let a = Reading.Empty;
let b = Reading.Value(42);
let c = Reading.Text("temperature");
```

A variant declares either no data or one by-value payload type in parentheses. A payload constructor requires exactly one argument, checked using ordinary Aevix assignment rules, including checked integer literals. A data-free variant is a value, not a call. Variants belong to their declared enum type: an identically named variant on a different enum does not substitute for it. In this implementation, payloads may be numeric scalars, `bool`, `string`, slices of those types, or an enum whose variants carry no data. The latter is useful for domain error codes; equal discriminators from different enum types are not interchangeable. A flat record can be a payload if every field is primitive or a unit enum. Fixed arrays as variant payloads and nested tagged enums are not supported.

An enum with no payload declarations retains the 0.14 representation and behavior. An enum with at least one payload has the new representation for all its variants, even empty ones.

## Patterns, scope and results

Use the enum name and variant in a pattern. A data-free pattern has no parentheses. A data-bearing pattern binds one identifier; write `_` to discard the payload without declaring a local name. A pattern is not a function call or an equality test against a value. In particular `Reading.Value(42)` is a constructor expression, not a way to match only the integer 42.

```aev
let text = match (c) {
    case Reading.Empty => "(empty)",
    case Reading.Value(n) => to_str(n),
    case Reading.Text(s) => s
};
print text;
```

The binding exists only in its arm and may shadow an outer variable there. The selector expression is evaluated once. Only the selected arm runs. A match used as an expression returns its selected arm's value; the arm types must agree. For statement matching, write `case Reading.Text(s): { print s; }`; the value-binding rules are the same. Without `default`, list every variant exactly once. With `default`, the unlisted variants select it; duplicate cases remain errors.

For an imported enum use its module alias for the constructor, type and pattern, for example `sensor.Reading.Value(42)` and `case sensor.Reading.Value(n) => n`. To print or compare a data-bearing enum explicitly, match it and choose what the program should print or compare. Its hidden tag and inactive slots are not printable fields, including when nested in a record or array.

## Storage, lifetime and cleanup

The current LLVM backend lowers a tagged value to a 32-bit discriminator and typed payload slots. Alignment and padding follow the backend's target layout. The carrier itself does not allocate arena storage. Construction evaluates its argument once and initializes the active slot; value copies preserve the tag and payload. The layout is an implementation detail, not a C ABI, stable wire format or file serialization format.

A string or slice payload copies the ordinary descriptor, not the underlying bytes or elements. Its lifetime does not change just because it is wrapped in an enum or extracted in a match arm. It cannot be assigned outside the epoch that owns its storage. A scalar extracted from an arm does not carry the selector's arena storage. When a statement arm exits its block, ordinary lexical cleanup still applies: an arm's `defer` runs on a normal return in the usual LIFO order.

[Runnable example](examples/tagged_reading.aev) · [Expected output](examples/tagged_reading.stdout)
