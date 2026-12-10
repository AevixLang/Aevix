# Native Aevix distribution

The supported release targets are macOS ARM64 and Linux x86-64. See the [installation guide](install.md) for verified downloads, the release signing key, and system requirements. This document describes release engineering; no Homebrew tap is published.

## Layout

Public binaries are in `bin/`. Native stages and the standard library are in `libexec/aevix/`; bundled LLVM tools, runtime resources, and loader-relative libraries live under the same tree. The Go CLI locates the tree from its real executable path, so the user can run it from any directory, including via a link in PATH. `aevix doctor` prints the paths selected. An installed tool never silently substitutes PATH LLVM for a missing bundled LLVM tool.

Go, CMake and Python are needed to build and test the compiler from source, not to use the binary package. Fetching dependencies from a Git remote still requires Git; the compiler itself does not use it. On macOS an Apple SDK is **currently still required** to link generated programs. The verified prototype uses its bundled LLVM/Clang and discovers the installed Xcode SDK and Apple linker. A CLT-only and a truly CLT-free machine have not been demonstrated. No Apple SDK is redistributed. On Linux the selected libc, startup objects, and the distribution's system headers/libraries must be available; the precise minimum glibc and packaging prerequisites must be confirmed on the oldest supported VM.

## Build and consume the archive

From a checkout built with `python3 bootstrap.py`, set the verified LLVM 23 toolchain prefix and supply the exact notices from that build. With Homebrew LLVM the library inventory has LLVM, Clang, Z3 and Zstd; include the LLVM, Z3 and Zstd licenses. On Linux build against the intended glibc baseline; use matching clang, opt, llc, llvm-profdata and ld.lld, and install patchelf in the builder. On Ubuntu, LLVM's CMake configuration also requires development headers for zlib and zstd; use the full builder dependency list in the native distribution workflow, not only the runtime libraries. Audit every bundled library and license in `share/aevix/` before approving release. All LLVM tools must come from one trusted prefix. The package-builder script may inspect the trusted local native binaries with the platform loader. When building from a privately unpacked LLVM distribution with no dpkg records, pass each unmatched dependency's matching verified notice as `--license-for SONAME=PATH`. Don't use shell wrappers in the supplied LLVM prefix: packaging needs the actual native binaries. When building from an exported Git archive instead of a checkout, verify its embedded commit ID with `git get-tar-commit-id` and pass that full ID via `--source-commit`.

```sh
python3 tools/distribution/build_bundle.py --llvm-prefix "$LLVM_PREFIX" \
  --version "$VERSION" --output "./aevix-$VERSION-$TARGET.tar.gz" \
  --license "LLVM.txt=$LLVM_LICENSE" # add each required dependency notice
(cd tools && go build -trimpath -o "../aevix-install-$TARGET" ./cmd/aevix-install)
sha=$(cut -d ' ' -f1 "aevix-$VERSION-$TARGET.tar.gz.sha256")
tools/distribution/check_installed.sh "./aevix-install-$TARGET" \
  "./aevix-$VERSION-$TARGET.tar.gz" "$sha" "$VERSION"
```

Do the smoke run in a fresh job using these exact artifacts and follow it with the full report example. It creates an isolated prefix and project (paths with spaces and non-ASCII text), clears external PATH and LLVM loader settings, compiles an imported standard-library module, checks invalid input, and uninstalls without touching the project. Also run source compiler checks, both toolchain profiles and a real two-account system installation in a throwaway VM at release time. The runner host's SDK and system libraries still exist even when PATH is scrubbed; this smoke test does not prove they are unnecessary.

## Locked release candidates

The distribution job emits `aevix-toolchain-$TARGET.lock.json` alongside the
archive. It records exact native tool executables and versions, the nlohmann
header tree, and the host libc or Xcode and SDK identifiers. Verify the same
lock before a deliberate rebuild with the same actual compiler tools:

```sh
python3 tools/distribution/toolchain_lock.py --llvm-bin "$LLVM_PREFIX/bin" \
  --nlohmann-header "$JSON_HEADER" --verify "./aevix-toolchain-$TARGET.lock.json"
```

Archive the original lock with the source commit and artifact checksums.
A lock establishes these inputs, not bit-identical archives across operating
systems or different SDKs, and is not a signature. The installed consumer job
also builds the single-file backup example twice from its unchanged offline
lock. On Linux the two example binaries must match byte for byte; on both
targets its fault and recovery tests must pass using the installed Aevix.

## Signed install rehearsal

The distribution matrix signs each **CI fixture** with a disposable Ed25519
key generated in memory. The independent job checks a clean install,
rejection of a bad signature and a shortened archive, the active install
link, the report and backup examples, and removal. The real release key is
never present in CI. The rehearsal key and output do not authorize a release.

## Signed launcher and Homebrew

Build assets with names `aevix-$VERSION-$TARGET.tar.gz` and `aevix-install-$TARGET` for both target names `darwin-arm64` and `linux-amd64`. A maintainer holding the release key signs the following exact UTF-8 text with Ed25519, using LF and the last LF included:

```text
aevix-release-v1
<TARGET>
<VERSION>
<lowercase archive SHA-256>
```

Pass a JSON object containing `public_key` (hex encoding of the independently pinned 32-byte Ed25519 public key) and `signatures` (one hex-encoded detached signature per target) to:

```sh
python3 tools/distribution/render_release.py --version "$VERSION" \
  --assets ./release-assets --signed ./signatures.json --out ./release-output
```

The generated sh launcher downloads archives and the installer as a normal user, accepts only HTTPS, checks both pinned digests, and invokes the installer. Only `--system` requests sudo, to install already downloaded files into the root-owned prefix. The installer independently checks the archive digest and detached signature, stages and validates contents, and atomically switches versions. Docs must show a **single command** that downloads the versioned launcher, verifies its published independently trusted SHA-256 **before** invoking it, and passes `--system` or `--user`. Do not publish an unpinned `curl | sudo sh` command. The generated `aevix.rb` is reviewed and tested separately before committing to the organization's optional Homebrew tap; this repository does not publish the tap.

The raw installer (for an already verified local archive) supports an explicit absolute prefix, defaults to `/usr/local` in root `--system` mode and `~/.local` without sudo, refuses unrelated files in the public bin directory, and does not alter shell profiles. Linux login environments must include the configured system bin directory in PATH; system mode is not a substitute for that host convention. A user can switch to a previously staged version with `aevix-install switch --version <version>`. The same `--system` and `--prefix` options apply to switch and uninstall. Uninstall removes command links and leaves verified version directories for recovery; it does not remove projects or the user build cache.

Before release, verify the launcher's checksum and offline signature key distribution, confirm the exact CI artifact and package hash, audit dynamic loader dependencies and both signing/notarization requirements, and prove fresh OS support. No signing key or privileged system installation is needed in ordinary pull-request tests.
