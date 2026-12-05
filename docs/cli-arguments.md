# Command-line arguments

Import `std:args` and call `parse_args(names, takes_value)` with two arrays in
matching order. An entry such as `--output` may take one separately supplied
value, and an entry such as `--verbose` may be a flag. The result exposes
`seen` and `option_values` using the input schema's indexing. A value may be
empty or start with a single hyphen; a second long option never becomes a
value by accident. `--` marks the rest as positional, including anything
starting with two hyphens. Positional results preserve input order; only
the first `positional_count` entries are valid. No short aliases or
`--name=value` syntax are interpreted by this API.

The parser does not print, exit, or open any paths. On error, `code` is 1
(invalid schema), 2 (more than 256 arguments), 3 (unknown option), 4
(duplicate option), or 5 (missing value). `index` is zero-based and `token` is
the relevant argument when available. On error no array entries are valid. At most
64 named options are permitted.
