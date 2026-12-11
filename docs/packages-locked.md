# Reproducible Aevix packages

Use `aevix-pm install --locked` in a project whose `aevix.toml` and
`aevix.lock` you already have. It validates the declaration against the lock
without rewriting either file. A stale lock is an error; review the change
and explicitly add/update the dependency before committing its new lock.
Build and run do not download dependencies.

HTTP registry downloads have a 30-second deadline per request, including
reading the body. Indexes are limited to 1 MiB, downloaded package archives
to 32 MiB, and expanded tar streams to 256 MiB and 30,000 entries. Failed
HTTP downloads do not replace an already installed package.

```sh
aevix-pm install --locked
# Later, with the verified cache already populated:
aevix-pm install --locked --offline
```

Frozen installs stage and validate the complete dependency set before moving
new packages into `lib/`. A bad download, stale or corrupt cache entry, or
invalid graph leaves the previous package set in place. An interrupted process
or machine failure during a multi-directory replacement is not a durable
filesystem transaction.

`--offline` implies `--locked`. It never starts Git fetch or contacts a registry.
The first online frozen install populates the verified source cache when
possible. Override the default user cache with `AEVIX_CACHE_DIR`. An offline
miss names the package instead of downloading it automatically. A Git lock needs
a full commit and tree digest for offline restoration; re-add older Git pins
that lack a digest. Legacy locks can be installed when their pins agree with
the current manifest, but they cannot detect a declaration edit that still
satisfies every old pin. Locks written by current commands record a fingerprint
of the package identity and dependency declarations, ignoring comments,
ordering, and build/test settings.

A working-tree path is not immutable. Use `aevix-pm vendor` to create a
checked snapshot, or use a Git/registry dependency for unattended builds.
Distribute only source for a reusable package: pin all dependencies, including
transitive ones, in the consumer's root manifest and lock. One version and
one source are allowed per name. The installer follows package manifests in
sorted order and errors on cycles, missing transitive pins and conflicting
requirements. It never silently re-resolves the graph. Packages with their
own nonempty nested lock need to be republished without it, so the compiler
uses the same root lock as the package manager.

## Previewing an update

```sh
aevix-pm update my-lib --dry-run
aevix-pm update --dry-run
```

The preview reports the old and proposed version and Git commit in dependency
name order. With a name, only that dependency is selected; other lock pins
remain fixed. Without a name, Git and local path dependencies are selected
and registered package versions stay pinned. Registry upgrades still need
`add --registry`.

Preview does not write `aevix.toml`, `aevix.lock`, `lib/`, or the package
cache. It may inspect verified installed or cached packages and can fetch
from declared remotes into temporary directories, which are removed. A
conflict names the chain, the requested range and the proposed root pin;
the exit status is nonzero. The preview validates the existing root-pinned
graph, not all possible versions, and is not an immutable plan for applying
the result: remote tags can change between commands.

## Publishing to a test registry

1. In a package with its own `aevix.toml` and `.aev` sources, run:
   `aevix-pm publish --registry /path/to/registry`.
2. In each consumer, run `aevix-pm add my-lib --registry /path/to/registry --version 1.0.0`
   and add any indirect dependency pins the same way.
3. In each consumer, run `aevix-pm install --locked`, import the library
   (for example `import "my-lib:lib";`), and build.
4. Reuse the same cache to run `aevix-pm install --locked --offline`
   without the registry. Portable teams should use a shared registry URL
   instead of personal absolute directory paths.

A directory registry refuses to overwrite an existing package version.
Publish exports `.aev` sources, the root manifest, and conventional root
licensing/readme files. It excludes hidden files, downloaded dependencies,
the lock, unrelated files and normal build output; review all included source
before publishing. This flow uses a private directory registry. It does not
publish to a public service.

## Inspect and clean the local package cache

```sh
aevix-pm cache path
aevix-pm cache list
aevix-pm cache list --json
aevix-pm cache clean --key PACKAGE_KEY --dry-run
aevix-pm cache clean --key PACKAGE_KEY
aevix-pm cache clean --all --dry-run
```

Copy the exact key shown by `cache list`. It distinguishes multiple builds
or sources of a package even if their names and versions match. The layout
column indicates how the entry is stored, not whether its present contents
have been reverified. A locked install continues to check content integrity.

Cleaning requires a key or explicit `--all` and only removes recognized
download-cache entries, not the cache root, project dependencies in `lib/`,
lockfiles, or compiler build files. `--dry-run` does not modify anything.
After cleaning, an offline restoration in a fresh project can miss entries;
run `aevix-pm install --locked` with a network connection to download them again.

In toolchains that provide the unified CLI, `aevix pkg` delegates to the
package manager from the same installation. For example,
`aevix pkg cache list` and `aevix-pm cache list` work the same way. Scripts
using `aevix-pm` do not need to migrate.
