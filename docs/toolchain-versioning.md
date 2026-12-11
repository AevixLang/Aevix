# Aevix 0.16 toolchain roadmap

This is a proposal for the next release, not a description of the current CLI.
Use the [signed installation instructions](install.md) for the published release.

## User experience

1. A verified one-command installer, documented in the README, creates a
   user installation by default. The online installer fetches only missing
   components. Keep a complete signed bundle for offline installs.
2. Install exact Aevix versions alongside one another. The project can pin
   one exact version with a checked-in `.aevix-version`. It must have no
   effect on aevix.toml's package version or dependencies.
3. Selection order: explicit `aevix +VERSION`, then the nearest project pin,
   then the user's default. An unavailable pin fails with a concrete install
   command. Ordinary builds must neither download anything nor silently
   switch toolchains.
4. Planned commands: `aevix toolchain install VERSION`,
   `aevix toolchain list`, `aevix toolchain pin VERSION`,
   `aevix update --check` and `aevix update`. An explicit update changes
   the default only after verification and a local smoke check. Pinned
   projects do not change; the old version stays available for rollback.
   A background check may notify when enabled; no silent updates.

## Implementation order

- Reuse the installer's existing version directories and its atomically
  switched default. Add a stable dispatcher outside individual versions so
  an older installed toolchain need not understand new manager commands.
  For legacy full archives, keep the current layout readable.
- Implement listing, exact overrides and project pins as local operations.
  Install and select are separate operations: adding a missing pinned
  version need not change the default.
- Publish separately signed, platform-specific components when the format
  is ready. Test the split and full layouts on both native runners. Only
  then add signed release discovery and explicit default updates.

## Local selection in the 0.16 development build

The versioned installer sets up one launcher for `aevix`. It can select an
earlier full bundle installed under the same prefix; old bundled compilers
do not need updates. The legacy `aevix-pm` and `aevix-family` commands still
follow the default version. Use `aevix pkg` for operations through the selected
compiler.

- `aevix +0.16.0 build` uses that exact installed version for one invocation.
- `aevix toolchain pin 0.16.0` writes the exact installed version next to
  the nearest project manifest. Use `pin --replace 0.16.0` to replace an
  existing different pin; pinning does not change the default.
- A file named `.aevix-version` with one exact version pins commands run
  from its directory or a child directory.
- `aevix toolchain list` shows installed versions and the default; `aevix
  toolchain which` reports the concrete executable selected in this directory.
- `aevix toolchain install 0.15.0` downloads and verifies an exact stable
  version in a managed user prefix. It stages the version without changing
  the default. Do not run this command with sudo; use the signed installer
  for system-wide installation.
- `aevix update --check` compares the installed default with an authenticated
  stable release for this platform. It checks signed metadata only; it
  does not download the archive, switch versions, or change project pins.
- `aevix update` stages a newer signed release and makes it default only
  after compiling and running a local test program. It keeps older compilers.
  `aevix toolchain use 0.15.0` checks and switches back to that installed
  version. Project pins continue to select the same versions. Concurrent
  changes to the default cause activation to stop rather than override them.

Selection and builds do not download releases. The installer can still stage
a downloaded bundle without changing the default, and switch between installed
versions without removing either one. The additional update commands are
release-plan work until tested.

## Sharing the LLVM component

Each release specifies the exact compatible LLVM/Clang dependency for its
platform, bound to verified release metadata. Reuse an installed component
only when its identity and recorded integrity match. Do not select
arbitrary tools from PATH or link old versions to a mutable llvm/latest.
Keep incompatible LLVM builds side by side. Install into staging directories
and activate only after verification. Never remove a component referenced
by another installed toolchain. Forge can become a component later; this
proposal does not make it the default backend.

## Release acceptance

- A clean macOS ARM64 and Ubuntu x86-64 user install builds a small program.
- Installing two releases that pin the same verified LLVM stores one copy;
  installing a release with a different LLVM does not break the others.
- Two projects pin different versions and build offline on the same host.
- A missing pin, corrupt download, invalid signature, failed link probe or
  interrupted update leaves the last working default and old pins intact.
- Test one deliberate rollback and one complete install using only local
  files. Keep the existing system install and script entrypoint compatible.

### Split package candidates

The native bundle builder accepts `--split-output DIRECTORY` to emit a
core archive and a content-addressed LLVM archive in addition to the complete
offline bundle. The LLVM component contains both the LLVM binaries and their
adjacent loader libraries. Extracting both archives into one staged root
preserves the paths the native loader expects. Candidate metadata includes the
target, version, byte lengths and SHA-256 values for both archives. These
are unsigned when they leave the builder. An authenticated release signs
this exact manifest with the release key. The installer uses a shared
content-addressed tree only after verifying its signed digest; a second
installation does not need the LLVM archive if this tree is already present.
Cached tools and active versions have read-only hard-linked files with the
original loader paths. A damaged shared tree blocks component installation
rather than falling back to unverified bytes.

`aevix-install component-plan` checks signed metadata and tells a caller which
components are needed without changing the prefix. `stage-components` and
`install-components` accept the signed metadata and core archive, plus the
LLVM archive when missing. A complete authenticated full bundle remains
supported and has the same release identity.

For 0.16 and later, managed online staging uses the signed split manifest.
It downloads the core archive and only downloads LLVM when the local plan says
it is missing. The split manifest also binds the full archive digest;
a mismatching or corrupt split release is rejected rather than silently
replaced with another download. Older signed full releases remain installable.
