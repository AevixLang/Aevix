# Aevix caches

The compiler and package manager have separate caches. Removing a compiled
object triggers fresh code generation when needed. Removing a package download
can affect later offline installs. Neither operation removes project files.

| What | Inspect | Preview removal | Remove one entry |
| --- | --- | --- | --- |
| Compiled objects | `aevix cache list [--json]` | `aevix cache clean --all --dry-run` | `aevix cache clean --key KEY` |
| Package downloads | `aevix pkg cache list [--json]` | `aevix pkg cache clean --all --dry-run` | `aevix pkg cache clean --key KEY` |

Both commands support `info` and `path`. Use the exact key shown by the
corresponding cache. `clean` requires either `--key KEY` or `--all`; it does not
remove the cache directory. Add `--dry-run` to see the selected entries without
touching them. Compiling and linking can recreate object entries after cleanup.
