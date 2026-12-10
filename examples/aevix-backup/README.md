# Aevix Backup, single-file acceptance project

This example is written entirely in Aevix. It copies and restores the contents
of one file at a time; it does not archive directories or preserve metadata.

```sh
aevix build --mode release -o backup
./backup dry-run report.bin
./backup copy report.bin report.snapshot
./backup check report.snapshot
./backup restore report.snapshot recovered.bin
```

All successful commands print two decimal numbers: payload length in bytes and
Adler-32. Dry-run is read-only. Check opens the archive read-only and verifies
the entire payload. Data is streamed in 32 KiB blocks, with a 512 MiB input
limit. Adler-32 catches accidental damage; it does not authenticate data.

The archive contains three newline-terminated lines before the raw payload:
`AEVIX-BACKUP-1`, byte length in decimal, and Adler-32 in decimal. No paths or
permissions are taken from the archive. Restore writes to the explicit path
you supply. Use a trustworthy output directory and separate source and output
paths. On POSIX, the destination is replaced atomically only after the staging
file has been written, closed, and verified. During copy, the source is read
twice and the two lengths and checksums must match. A detected error leaves
the previous destination intact. A forced kill may leave a
`.aevix-output.*` temporary file beside the old destination, which can be
removed when no backup process owns it. This is not a guarantee of persistence
after power loss. Named pipes can block and are used only in fault tests.

Run the fault and round-trip tests with:

```sh
python3 test_backup.py --aevix "$(command -v aevix)"
```
