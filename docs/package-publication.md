# Aevix package publishing and trust proposal

This describes the public registry planned for Aevix 0.16, not the current
default of the package manager. See [reproducible packages](packages-locked.md)
for existing explicit registry and lockfile commands.

## Package and publication

- A library can live in an ordinary GitHub repository. Its root contains
  `aevix.toml`, its Aevix sources, a README, and a license. The manifest
  declares the package identity, version, minimum compiler version, and
  dependency requirements. Published source packages exclude generated
  files, dependency caches, and the repository's development lockfile.
- A release maps one identity and exact version to an immutable archive.
  A maintainer can create a tagged GitHub release or publish its deterministic
  source archive to approved storage. The registry records source provenance,
  the hosting account that controls the name, and the archive digest.
  Moving a Git tag cannot change an entry that has already been published.
- Use qualified names such as `owner/package` in the registry. Discover by
  name and show the owner before adding; do not silently choose another owner
  on a name collision. An official namespace is reserved to the project.
  Existing explicit local and Git dependencies remain valid.

## Trust and installation

- Allow both official packages and community packages. A verified publisher
  badge means ownership of the namespace was checked, not that every release
  was audited. Distinguish that badge from official status and from a
  security review. Unverified packages are displayed as such and require
  an explicit opt-in on first add; committed locks keep that decision
  reproducible in CI.
- Sign the index metadata using an independent registry key. Pin the root of
  trust in the official CLI, specify key rotation and merge rules, and check
  freshness on online updates. A self-declared badge, unsigned hash in the
  same untrusted directory, or HTTPS alone is not publisher verification.
- Verify SHA-256 of archive bytes before extraction. Preserve source, version,
  digest and selected dependency graph in `aevix.lock`. Installation keeps exit
  failures explicit, validates the graph and safely stages files before
  switching the installed set. Do not execute package-provided install
  scripts. Reject native binaries in the first source-only registry.
- Retire unsafe release versions from new resolution without substituting a
  different archive under an old lock. Show a clear diagnostic for revoked
  packages during online validation. Offline rebuilds cannot learn newer
  advisories and should not claim they can.

## First release acceptance

1. Publish one source-only library from a GitHub tag, register an identity,
   and add it by qualified name without supplying an ad hoc registry URL.
2. Install a verified and an unverified example, with explicit policy and
   visible provenance. A look-alike never overrides an existing lock.
3. Reject an altered archive, stale or invalid signed index, wrong compiler
   range, conflicting transitive pin, or prohibited archive entry before
   replacing existing dependencies.
4. Commit the lockfile and rebuild with no network after populating the cache
   on both supported platforms. Preserve existing explicit local/Git/HTTP
   workflows in the migration.

## Signed catalog v1 wire format

The catalog envelope is JSON with base64 `payload` and hex `signature`.
The signature is Ed25519 over the UTF-8 bytes of
`aevix-package-catalog-v1\n` followed by the unmodified payload bytes. The
consumer receives the public key independently, not in this envelope.

The payload has `schema: 1`, RFC 3339 `issued_at` and `expires_at`, and a
`releases` array. The consumer rejects expired catalogs and envelopes whose
declared validity exceeds 30 days. Each release entry contains:

- `name`: lowercase qualified GitHub identity, such as `some-owner/my-lib`.
- `version` and `min_compiler`: stable exact versions `major.minor.patch`.
- `commit`: the full lowercase 40-hex source commit.
- `archive_sha256`: the 64-hex digest of the archive file bytes.
- `publisher`: `official`, `verified`, or `unverified`; `revoked: true`
  blocks new installs. An official release must be in the AevixLang namespace.

The version's asset is `aevix-package.tar.gz` on tag `v<version>` in the
named repository. The digest, not a mutable tag or URL, pins its bytes.
The published trust root, network discovery, lock integration and cache
acceptance are separate from validating this envelope.

## Produce the GitHub release asset locally

From the library project, run `aevix pkg pack` to create
`aevix-package.tar.gz`, or supply `--out FILE`. It reports the exact archive
SHA-256 and refuses to replace an existing file. A package requires a stable
version and a top-level README and license; the packer includes Aevix source
and supported documentation, not build outputs, native binaries, a
development lockfile, a vendored dependency tree or hidden files.

Attach the resulting asset to tag `v<package version>` in the matching GitHub
repository. Packing itself only prepares a local file; it does not push a tag,
upload the archive or create a catalog entry.

Use `aevix pkg search owner/name` or `--json` to inspect releases in a signed
catalog. Only a build stamped with the separate official catalog public key
can use the official endpoint. A source build with no configured key fails
closed instead of trusting an index obtained from the network.

Use `aevix pkg add owner/name` to install the newest available catalog
release, or select `--version X.Y.Z`. `--as alias` assigns the local import
name independently from the publisher and repository. For example, an alias
`stats` is imported with `import "stats:lib" as stats;`. A package from an
unverified publisher requires `--allow-unverified` at first add. Revoked
releases cannot be added.

Commit the updated manifest and lock. The lock pins the qualified identity,
source commit, publisher designation, raw archive digest and extracted tree
checksum. `aevix pkg install --offline` uses that exact verified cache entry
and refuses to substitute another source or release. Offline execution does
not learn about revocations issued after the package was cached.

## Maintainer workflow for the first official library

The first official package is the source-only report codec already used by the
Aevix report example. It is co-hosted as `aevixlang/aevixlanguage`, so it does not
require a separate registry service or account. The release builder prepares
`aevix-package.tar.gz` from the exact candidate source. The same package bytes
must be produced by both native jobs.

The [catalog public key](keys/aevix-catalog-ed25519.pub.pem) is separate from the
toolchain release key. Sign the catalog offline from the verified release asset
and publish the resulting envelope at `catalog.json` on the repository's
`package-catalog` branch. Existing package versions retain their recorded source
commit and archive digest. The maximum envelope lifetime is 30 days; an expired
catalog must be re-signed and republished before new online adds work. Existing
locked builds can continue from their already verified sources without a network.
