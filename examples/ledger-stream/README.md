# Streaming TSV ledger

This multi-module example compiles against the checked-in, lock-pinned local
`ledger_format` package. It reads a tab-separated journal without loading the
entire file, sums signed 32-bit cents per category, and prints totals in
first-seen order. A nonzero exit reports the first error to stderr without a
partial report on stdout.

From this directory, with Aevix and its package manager built:

```sh
aevix-pm install
aevix test
printf 'food\t120\nbooks\t50\nfood\t-20\n' > inputs.tsv
aevix run -- inputs.tsv
```

Expected stdout:

```text
food	100
books	50
```

There is no header. The input permits LF or CRLF and skips blank rows. A
category is 1–48 ASCII letters, digits, underscores, or hyphens; names are
case-sensitive. The amount is decimal cents with an optional leading minus.
The example caps lines at 4096 bytes and categories at 512, and checks both
input and aggregate overflow. The bounded category table lives outside the
row epoch and retains only one copy of each unique category; each epoch
releases row data before proceeding.
