# Modules, projects, and source checks

**English** · [Русский](modules.ru.md)

This chapter covers the Aevix 0.16.0 frontend and CLI. Import resolution and project configuration are separate: an import resolves a source path or dependency name; a project manifest selects an entry point and can supply build information.

## Entry source and module syntax

A program starts from one entry source file. Imports appear at the top level and comprise a plain double-quoted string with an optional alias:

```ebnf
import = "import", plain-string, [ "as", identifier ], ";" ;
qualified-name = identifier, { ".", identifier } ;
```

These are syntax examples, not one standalone program:

| Example | Meaning |
| --- | --- |
| `import "helpers";` or `import "./helpers.aev";` | Path import; merge declarations without a namespace. |
| `import "helpers" as helpers;` | Qualify declarations as `helpers.name`; calls, named types, struct literals, and enum variants can use the alias. |
| `import "std:math";` or `import "std:";` | Import a shipped standard module or the shipped standard-library entry. |
| `import "mydep:codec";` | Resolve module `codec` in the pinned dependency `mydep`. |

In the native frontend, a nested import such as `func f() { import "helpers"; }` is rejected. An interpolated path is not a plain string token and cannot be used after `import`. Keep top-level source separate from an arbitrary file extension in normal usage; the explicit-file command-line path is also distinct from the project manifest's stricter `.aev` rule.

## Explicit module exports

A module with at least one top-level `pub` declaration opts in to strict
exports. It exports only declarations marked `pub` and does not re-export
names brought in by its dependencies. The module's own code can still use
private helpers and dependencies. A public signature cannot name a private
type. Types imported as public by their original module can still be named
where the caller imports that module directly.

```aev
func twice(value: int): int { return value * 2; }
pub func score(value: int): int { return twice(value); }
```

Outside this module only `score` is visible. Without any `pub` declarations
the module retains the legacy behavior described below. `pub` is contextual
and can still be used as an ordinary identifier where it is not marking a
top-level declaration.

## Path, standard-library, and package resolution

The resolver trims leading and trailing ASCII spaces in the specifier and classifies it:

1. `std:` uses the toolchain's standard library. The compiler tries `AEVIX_STDLIB` if set and then its configured standard-library directory. Standard modules need no lockfile dependency.
2. An absolute filesystem path is searched directly.
3. Another specifier containing a colon uses the first colon to split `package:module`. The resolver walks upward from the importing file's directory to find an `aevix.lock`. It reads a dependency's explicit path relative to the lock directory, or its versioned installation directory under `~/.aevix/pkg`. An empty module part uses the package directory's entry resolution. The frontend does not install a missing dependency or write the lockfile during compilation.
4. Other paths are tried in the importing file's directory, then `lib/` under the nearest ancestor containing `aevix.toml` or `aevix.lock`, then nonempty entries in the colon-separated `AEVIX_PATH`. If no ancestor qualifies, the importing file's directory is used as the root of that `lib/` lookup.

For a candidate base plus specifier, the resolver tries an exact regular file, then the `.aev` suffix if absent, then `lib.aev` if the candidate is a directory. Resolved file paths are canonicalized. Repeated flat imports of the same canonical source are deduplicated. A circular chain, including a file importing itself, is rejected; an alias does not hide a cycle.

## Visibility and top-level execution

The importer merges **function, struct, and enum declarations**, not the executable body of a library. A library's file-scope `print`, `let`, region blocks, and other executable statements do not run as an import side effect and are not exports. Put shared values behind functions instead of expecting imported top-level bindings. The entry source's own file-scope statements are retained.

There is no public/private export keyword in this edition. Flat imports make the retained declarations available without a qualifier and can conflict with declarations from a different module or the entry source. Aliasing a module preserves a separate name prefix for its retained declarations; qualify accesses using the alias. Do not rely on generated identifier spellings or alias reuse as a visibility mechanism. Modules are imported declarations, not runtime namespace objects or independently initialized units.

Save this as `helpers.aev`:

```aev
struct Pair { x: int, y: int }
enum Flag { off, on }
func sum(p: Pair): int { return p.x + p.y; }
print "not run when imported";
```

Save this as `main.aev` next to it:

```aev
import "helpers" as help;
let p: help.Pair = help.Pair { 3, 4 };
print help.sum(p), help.Flag.on;
```

Run `aevix run main.aev` from the directory. This prints `7 on`, without the library's top-level message.

## Project versus explicit-file invocation

Place an `aevix.toml` at the project root. With no explicit source, `aevix check` searches upward from the CLI working directory for a regular manifest file and checks the manifest entry, defaulting to `main.aev`. The project entry is a project-relative `.aev` path to a regular file; a symlink may not resolve outside the project. The manifest parser supports the CLI's build/test subset, not an unrestricted TOML interface for all compiler settings.

```toml
[build]
entry = "main.aev"
```

- `aevix check --format json` checks the project's manifest entry and uses its `[native]` declarations. Check does not link the project or run its output.
- `aevix check main.aev --format json` checks that explicit source path. By default this path does **not** load manifest-native declarations. Imports still resolve using source/module locations.
- `aevix check main.aev --project --format json` opts into native signatures from the nearest manifest found starting at the source file's directory. It does not check or link object files. The file must resolve inside its project; changing the shell's working directory does not change which project is selected for that file.
- Use `aevix build` to verify backend code generation and linking, or `aevix run` to execute the native result. `check` succeeding does not establish that a program builds or that execution avoids a runtime trap.

See [native C interoperability](native-c.md) for a runnable example and
the distinction between checking a declaration and linking its object.

## Diagnostic examples

The JSON check uses `schema_version: 1` and `column_encoding: "utf-8-bytes"`. Empty diagnostics mean that no error was produced by check. Diagnostics with available source metadata describe the actual file and a possibly point-shaped range. The path can be an imported file rather than the entry file; parse errors in that module and semantic errors in its declarations can both point there. Diagnostics without reliable positions omit the location instead of guessing one.

| Situation | What to check |
| --- | --- |
| Path import not found | Importing source directory, the project's `lib/`, and the searched path list in the diagnostic. |
| Package missing or not pinned | The nearest `aevix.lock` and where that dependency is installed. `check` does not resolve or fetch new dependencies. |
| Conflict after two flat imports | Both files define a retained name; use distinct aliases or remove the conflict. |
| Circular imports | Follow the file chain and remove the cycle before building. |
| Native function undefined only in explicit-file check | Use manifest-entry mode or add `--project` to check the selected file against its manifest's `[native]` signatures. |

Implementation: [importer](../../../frontend/cpp/importer.hpp), [import regression tests](../../../frontend/tests/test_imports.py), [project manifest reader](../../../tools/cmd/aevix/project.go), [source selection](../../../tools/cmd/aevix/check.go), and [JSON check](../../../tools/cmd/aevix/check_json.go).
