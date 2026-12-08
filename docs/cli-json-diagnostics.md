# Machine-readable check diagnostics

`aevix check [file.aev] --format json` checks an explicit source file or the
nearest project's manifest entry. It emits one JSON object on stdout, including
when compilation fails. A successful check returns status 0; input, native tool,
or compiler failures return 1. Normal checks still print human-readable errors
without `--format json`.

An explicit file is checked without manifest-provided native signatures by
default. Use `aevix check path/to/file.aev --project --format json` to check
that file with the nearest `aevix.toml` found from the file's directory,
regardless of the current directory. The file must resolve inside its project.
This supplies the manifest's `[native]` signatures but does not check or link
native object files. Without a file, check still uses the manifest's entry.
The JSON schema and exit-status contract are unchanged.

Schema version 1 includes `schema_version`, `column_encoding` and a
`diagnostics` array. Diagnostic categories are `AEVIX_CHECK_INPUT` (CLI or
manifest), `AEVIX_TOOL` (failed to start or failed silently), `AEVIX_IMPORT`,
`AEVIX_PARSE` and `AEVIX_SEMA`. A diagnostic also includes `severity` and
human-readable `message`; do not match messages programmatically.

When known, `source` is an absolute path and `range` contains start and end
positions. Lines and UTF-8 byte columns start at one. A point has identical
start and end positions. No positions are fabricated for errors without
source attribution. Parse errors in imported modules name the affected
module. Semantic positions point at the actual source file, including for
nested and namespaced imports. Diagnostics without reliable attribution omit
both fields (for example, when checking an AST without its original source
companion). A semantic position is a point, not a full token span. Editor
clients should convert byte columns to their own position encoding.

The native compiler keeps a private .sources.json companion beside the AST.
It associates each resolved top-level statement and its subtree with its
original file. The AST JSON itself is unchanged; neither this companion nor
the native checker output is part of the public CLI diagnostic format.
