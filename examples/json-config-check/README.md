# JSON configuration checker

This multi-module example loads a local configuration file, checks JSON
syntax through `std:json`, and requires a top-level object. It does not impose
an application schema or evaluate object values. A valid file prints
`valid` on stdout. Bad JSON or a non-object root produces a diagnostic on
stderr and exit status 1; input/usage/limit errors use exit status 2.

From this directory, with Aevix built:

```sh
aevix test
printf '{"enabled":true,"port":8080}\n' > config.json
aevix run -- config.json
```

The example accepts at most 262144 normalized bytes and 4096 lines, with a
65536-byte line limit. Newlines in the assembled text are LF; diagnostics
report zero-based byte offsets into that text. Omission of the terminal
line ending does not affect valid JSON. The checker reads with bounded
line operations, assembles at most one bounded document, then validates
it; this is not an incremental JSON parser.
