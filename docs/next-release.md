# Aevix 0.16.0 release plan

Status: in development. Aevix 0.15.0 remains the published release. Items
marked for acceptance still need implementation or release validation.

## Toolchain installation and versions

- [x] Verified one-command installation entry in the README for 0.15.0;
  a staged version can be added without activating it.
- [x] Local selector preview: explicit version, project pin, default.
- [x] Integrate the stable launcher with the installer. List installed
  versions and resolve an explicit override or a project pin offline; keep
  pre-launcher full bundles selectable. Stage or roll back with the installer.
- [x] Add an offline toolchain pin command with explicit replacement.
- [x] Add an explicit signed update check with no installation writes.
- [x] Add online staging of an exact signed release without activating it.
- [x] Add explicit update and rollback with native smoke checks before activation.
- [x] Build and verify signed split packages; share one byte-exact LLVM tree
  per prefix and keep the full authenticated offline bundle.
- [x] Download only required signed components in the managed online installer.
- [ ] Verify first and subsequent exact release installs on both platforms.
- [ ] Validate two installed releases and distinct project pins on both
  release platforms. See [the toolchain plan](toolchain-versioning.md).

## Package publishing and CLI

- [x] `aevix pkg` delegates to the version-matched package manager; cached
  downloads can be listed or explicitly cleaned by key with a dry run.
- [x] [Package format and trust proposal](package-publication.md) recorded.
- [x] Pack deterministic source assets and enforce source-only package
  metadata, qualified identity, signature, expiry, publisher and archive SHA-256.
- [x] Add, lock and reinstall qualified packages with verified bytes,
  including from the offline cache. Existing local, Git and explicit registry
  dependencies remain supported.
- [ ] Provision the separately signed official catalog and verify one actual
  GitHub-published source library end to end on clean release installations.
- [x] Separate compiler-cache inspection and targeted cleanup, including preview.
- [x] Add zsh/bash completions for common commands and options.
- [ ] Verify CLI help across packaging and updates. Keep existing command names
  and `aevix-pm` compatible where safe.

## Library authoring in the language

- [x] Initial explicit generic record declarations and literals, including
  qualified imports and checks that distinct specializations do not mix.
- [x] Initial explicit generic function calls, parameterized slice arguments
  and `Option<T>` results, including same-specialization recursion.

- [ ] Support bounded user-defined type parameters on records and functions,
  with explicit type arguments as the first supported form. Instantiate each
  concrete combination once per build. A defined nominal type stays distinct
  from other combinations even when they have the same size.
- [x] Apply it to a growable standard list over scalar, string and supported
  user-defined record elements. Keep the existing typed lists.
- [x] Add a string-keyed dictionary with typed values, bounded growth and
  `Option<T>` lookup. Document the key and lifetime contract.
- [x] Add an ordered generic set with documented equality, ordering and limits.
- [x] [Explicit public module interfaces](module-exports.md), preserving
  legacy imports and keeping dependencies/private types out of public APIs.
- [ ] Bounds and diagnostics: check arity, concrete type compatibility,
  specialization growth, references and epoch escape. Give the user both
  the use site and declaration when both explain the error. After type
  substitution use the ordinary lifetime and cleanup checks, not a bypass.
- [ ] Test cross-module use, build identical programs with multiple concrete
  types, and reject type, ownership and visibility mistakes. A new compile-time
  feature must not require boxing or a garbage collector to make it work.

The design does not add traits, general specialization or complete
`async/await` in this release. Keep LLVM as the default; Forge compatibility
continues independently.

## Release gate

- [ ] Full syntax/reference snapshot in English and Russian and a migration
  guide from 0.15. Compile the runnable examples in the reference.
- [ ] Native CI and clean installation on macOS ARM64 and Linux x86-64.
  Exercise staging, failure and rollback, package trust, and real programs.
- [ ] Build and verify signed artifacts from the exact final commit. Publish
  only that commit and its tag. Keep the signed 0.15.0 release untouched.
