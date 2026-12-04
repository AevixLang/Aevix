# Machine-readable check diagnostics

`aevix check [file.aev] --format json` checks an explicit source file or the
nearest project's manifest entry. It emits one JSON object on stdout, including
when compilation fails. A successful check returns status 0; input, native tool,
or compiler failures return 1. Normal checks still print human-readable errors
without `--format json`.

Schema version 1 includes `schema_version`, `column_encoding` and a
`diagnostics` array. Diagnostic categories are `AEVIX_CHECK_INPUT` (CLI or
manifest), `AEVIX_TOOL` (failed to start or failed silently), `AEVIX_IMPORT`,
`AEVIX_PARSE` and `AEVIX_SEMA`. A diagnostic also includes `severity` and
human-readable `message`; do not match messages programmatically.

When known, `source` is an absolute path and `range` contains start and end
positions. Lines and UTF-8 byte columns start at one. A point has identical
start and end positions. No positions are fabricated for errors without
source attribution. Parse errors in imported modules name the affected
module. Semantic positions are omitted for projects that may compose
multiple files, because the native semantic stage does not yet preserve file
provenance across imports. Editor clients should convert byte columns to
their own position encoding.
