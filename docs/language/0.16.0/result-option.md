# Optional values and recoverable errors

[Русская версия](result-option.ru.md)

**Aevix 0.15 development reference.** There is no implicit exception unwind.
A recoverable error is an ordinary, typed return value.

## Choose a return type

- `Option<T>` has `Some(T)` and `None`. Use it when absence is expected and
  the caller needs no reason.
- `Result<T,E>` has `Ok(T)` and `Err(E)`. Use it when different failure
  reasons matter. A call returning Result cannot be a standalone statement
  whose value is silently dropped.
- An assertion or runtime fault is not an `Err`. The process can terminate;
  do not use a process abort in place of a recoverable error.

Use explicit type arguments at construction sites. Matching can infer the
type arguments from the matched value: `case Option.Some(value)` and
`case Result.Err(reason)`. Different instantiations are distinct types:
`Option<int>` does not implicitly convert to `Option<i64>`. There are no
user-defined generic types in this edition. Payload limits and internal
storage are described under [tagged enums](tagged-enums.md). In particular,
do not nest an Option inside a Result in the initial implementation.

## Propagate a Result with postfix `?`

```aev
enum Problem { Unavailable }

func amount(available:bool):Result<int,Problem> {
    if (available) {return Result<int,Problem>.Ok(42);}
    return Result<int,Problem>.Err(Problem.Unavailable);
}

func summary(available:bool):Result<string,Problem> {
    let n=amount(available)?;
    return Result<string,Problem>.Ok("count=" + to_str(n));
}
```

The operand is evaluated once at that position. On Ok, `?` yields the
payload. On Err, it returns the same error value from the enclosing
function. The enclosing function must return `Result<U,E>` with exactly
the operand's error type `E`; its success type `U` may differ. There is no
implicit error conversion and no `?` on Option. Use explicit match when
you need to change the error type or supply a fallback.

An error return follows ordinary scope exits, including active `defer`
in LIFO order and epoch cleanup. `?` does not move operand evaluation to
an earlier position: a short-circuited boolean expression or an unselected
match arm does not run the operand. If an error might borrow memory from the
epoch being exited, propagation is rejected. Extracting a reference from an
Ok does not give it a longer lifetime either.

[Runnable example](examples/result_cleanup.aev) · [Expected output](examples/result_cleanup.stdout)
