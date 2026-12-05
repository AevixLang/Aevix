# Aevix Join

Join two headerless TSV files without loading the input table or output into memory.
For example, attach a customer name to each order:

| Lookup columns | Input columns | Output columns |
| --- | --- | --- |
| customer ID, name | customer ID, order | customer ID, order, name |

From this directory, using the adjacent \`table-format\` package:

    aevix-pm install --locked --offline
    aevix test
    aevix build -o join
    ./join customers.tsv orders.tsv joined.tsv

Use \`-\` for the input table to read it from stdin. By default an unknown key
is an error; \`--skip-missing\` drops only those input rows. The output follows
input order including repeated input keys. Lookup keys must be unique and
nonempty. Fields are byte-exact and case-sensitive, with no quoting or escaping.
The two inputs accept LF, CRLF and a final line without a newline. Output uses LF.
Value fields may be empty; blank records are invalid. Errors include the input
name and one-based row, and malformed TSV adds the column and zero-based byte.

Limits: two columns per input, 4096 bytes per row, 2048 bytes per field,
8192 lookup records and a 4 MiB lookup budget (row bytes plus one delimiter
byte per row), and at most one million input rows. The bounded lookup is held
in an arena-backed hash table; working data for each input row is reclaimed
before reading the next. Use a normal, trusted output directory. Output must
be a file: Join only replaces it after input validation and a successful close
of the staged output. This provides atomic visibility on POSIX, not crash
durability; the new file does not inherit pre-existing metadata.
