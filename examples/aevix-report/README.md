# Aevix Report

A multi-module report CLI with bounded TSV input and JSON configuration/output.
Use an Aevix 0.10 installation. Keep the sibling `report-format` package and
this directory; the checked-in example exercises a pinned local dependency.

```sh
aevix-pm install --locked --offline
aevix test
aevix build -o ./aevix-report
./aevix-report fixtures/config.json fixtures/sample.tsv
./aevix-report fixtures/config.json - result.json < fixtures/sample.tsv
```

Input is two tab-separated fields per row: an ASCII category slug (1–48
characters, letters/digits/_/-) and signed i32 cents. Blank lines are
ignored, and the input may use LF or CRLF or end without a newline.
The JSON config defaults to 256 groups, 4096 bytes per line, any signed
i32 cents, and category first. Optional keys: `max_groups` (1–512),
`max_line_bytes` (1–65536), `min_cents` (signed i32), `amount_first` (bool),
`category` (a category slug to include). The config is limited to
16 KiB, and the input to a million physical lines.

Output contains the accepted row count and group count/sum in first-seen
order. Sums use signed i64. Diagnostics go to stderr, exit status 2; use
a file argument for safe replacement only once the complete report is ready.
Sending the completed report to a pipe cannot make a failed pipe write atomic.
