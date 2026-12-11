# Changes from Aevix 0.15.0 to 0.16.0

**English** · [Русский](CHANGES.ru.md) · [0.16 reference](README.md) ·
[0.15 reference](../0.15.0/README.md)

Development notes, not a released changelog. Details will be frozen when the
release's native packages and compatibility tests are verified.

- Functions and records accept explicit user type parameters. Ordinary
  monomorphic declarations and the existing `Result<T,E>` and `Option<T>`
  behavior remain valid.
- `pub` opts a module into an explicit export boundary. If migrating an
  existing module, mark all declarations that callers need and import
  dependencies directly instead of relying on implicit re-exports.
- `std:collections` adds generic list, string-key dictionary and ordered set.
  Their limits, value contracts and memory ownership are described in the
  [generics chapter](generics.md).
- The versioned installer supports a stable launcher and project pinning.
  Existing signed full bundles can coexist under a managed prefix.
  `aevix cache` and `aevix pkg cache` refer to separate caches.
