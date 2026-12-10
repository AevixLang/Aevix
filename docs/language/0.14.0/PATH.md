# Lexical POSIX paths

**English** · [Русский](PATH.ru.md) · [Standard library](stdlib.md)

`import "std:path" as path;` provides byte-oriented operations on path text.
Only `/` is a separator. These helpers do not open files, resolve symlinks,
check permissions, normalize dot segments, or confine a path to a directory.

- `path_join(base, right)` uses an absolute right operand as-is. An empty
  right operand leaves the base unchanged. There is no implicit normalization.
- `path_is_absolute(value)` checks the first byte for `/`.
- `path_basename(value)` removes trailing slashes and returns the last
  component. Empty input yields `""`; input consisting only of slashes yields `"/"`.
- `path_parent(value)` removes the final component and adjoining separators.
  Bare components and empty input yield `"."`; an absolute path without a
  parent component yields `"/"`. Interior separators are preserved.

For `"data//a///b/"`, the parent is `"data//a"` and the basename is `"b"`.
For `"data/../secret"`, the parent is literally `"data/.."`. Do not use any
of these functions as access-control checks. Substring results use the
current arena; constant results may be backed by static storage.
