# Aevix Catalog

The Catalog CLI gathers small TSV catalogs into a single persistent file.
It is a multi-module project with a locked local dependency on the sibling
table-format package.

    aevix-pm install --locked --offline
    aevix test
    aevix build -o catalog
    ./catalog import ./imports ./catalog.index
    ./catalog find ./catalog.index product-42
    ./catalog stats ./catalog.index

Each recognized source has the lowercase .tsv suffix and contains headerless
key<TAB>value records. Input supports LF, CRLF and a final line without a
terminator. Keys are nonempty; values may be empty. Keys are case-sensitive,
and only byte order is used: Unicode code units are not normalized. Keys and
values are byte strings and cannot contain NUL, tabs or line breaks. The
parser does not require UTF-8. Repeated keys are an error, even if they have
the same value. Other names are ignored, including subdirectories whose
names do not end in .tsv. Use a trusted directory of ordinary files because
the OS follows symlinks and special streams may block. Do not name the index
with the .tsv suffix inside the import directory.

The import examines up to 256 total directory entries, at most 8,192
records and 4 MiB of record payload (including the tab separators but
excluding line terminators). Each line is limited to 4,096 bytes and each
field to 2,048. The app does not recurse into subdirectories. Successful
publication atomically replaces the whole index; invalid input, a duplicate
or a failed stage leaves an existing index unchanged. This is atomic
visibility on POSIX, not crash durability.

The index starts with AEVIX-CATALOG-1, followed by canonical, byte-sorted TSV
records, written with LF. The sort makes output independent of directory and
input-file enumeration order. The find and stats commands validate the
whole index in a new process before returning output. Find prints the value
plus LF, or exits 3 when absent. Stats prints the number of records and the
sum of bytes in record lines, excluding the format header and line
terminators. Invalid input or index data exits 2.
