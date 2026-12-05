# Table Format

A source package for bounded, unquoted TSV records. It preserves empty fields
(including the last one), Unicode bytes and input column order. Quote
characters are literal, not a way to include tabs or newlines. Feed it records
from the core bounded `file_next` reader, which strips LF or CRLF and preserves
a final line without a delimiter. Reject file status errors before parsing.

`tsv_record(record, columns, max_field)` accepts 1–128 columns and
at most 65,536 bytes per record. The field size limit is in bytes. Returned
error fields are `code`, one-based `column` and zero-based `byte_offset`.
Code 1 is an invalid schema, 2 record too long, 3 NUL/CR/LF within a record,
4 too many fields, 5 too few fields, and 6 field too long. Access `cells`
only when the code is zero. When streaming, use an epoch per record and
do not keep record cells past that epoch.
