# The installed build's object cache

In an installed macOS ARM64 or Linux x86-64 bundle, project-mode
`aevix build`, `aevix run`, and `aevix test` can reuse the native object
from a previous successful build. The frontend, semantic checks and LLVM IR
generation still run fresh and the native linker runs each time. Changes to
a local C archive or object are picked up by the linker even on a hit.

Print timings with `aevix build -v` or `aevix run -v`. A hit skips LLVM
`opt` and `llc`; a miss or bypass still runs both. To compare with the
uncached path, run `AEVIX_OBJECT_CACHE=0 aevix build -v`.
Programs that produce less than 128 KiB of LLVM IR bypass the cache by default:
on tiny projects, checking the optimizer's dependency bytes can take longer
than running it. Use `AEVIX_OBJECT_CACHE=1` to try the cache on those projects.

The key includes the fresh AST and IR, project manifest, effective optimization
options, bundled tools and their identified loader dependencies. Imports and
native type signatures cannot leave old IR in use: they are applied even before
looking for an object. Private cache entries are content-verified, and a
missing, untrusted or corrupt entry only causes a rebuild. Failed builds or
optimizer invocations with diagnostics do not populate the cache.

Standalone-source, compiler-stage and profiling builds, and source-tree
toolchains do not use this cache. Installed builds bypass it if the platform
or loader dependencies cannot be identified safely. The cache is per user
under the OS cache location in `aevix/aevix-object-cache-v1`; it is not part
of the project or package dependency cache.

The cache retains up to roughly 256 entries or 512 MiB. Once full, existing
hits still work and the build stops saving new entries. If you want to free
that space, remove just the per-user object cache directory above with no
builds running. Aevix does not evict other files.
