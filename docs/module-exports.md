# Public module interfaces (0.16 development)

Use `pub` before a top-level function, record, or enum to define a module's
public interface. A file with at least one such declaration exports only its
own `pub` declarations. Unmarked declarations and imported names stay usable
inside the module, but cannot be imported through it.

```aev
func twice(value: int): int { return value * 2; }
pub func score(value: int): int { return twice(value) + 1; }
```

With `import "scores.aev" as scores;`, callers can use `scores.score`, not
`scores.twice`. With a flat import, only `score` is exposed without a
namespace. Public signatures may use built-in types, the module's public
types, or declared type parameters, but cannot refer to private types or
implicitly re-export a dependency's nominal type. Import the original
dependency directly where you need its public names.

Files that do not use `pub` retain the legacy import behavior. The marker is
contextual, so an ordinary variable named `pub` stays legal. Public visibility
does not bypass type, ownership, or lifetime checks.
