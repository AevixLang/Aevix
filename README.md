# Aevix official package catalog

This branch hosts the signed package catalog consumed by `aevix pkg`.
The compiler repository and release history are on the default branch.

The catalog binds each qualified package name and version to a source commit,
archive SHA-256, runtime compatibility and publisher designation.
Installers verify the signature against the separately published
[catalog public key](https://github.com/AevixLang/AevixLanguage/blob/main/docs/keys/aevix-catalog-ed25519.pub.pem)
and reject expired metadata. For the package contract, see the
[publication guide](https://github.com/AevixLang/AevixLanguage/blob/main/docs/package-publication.md).

Do not edit `catalog.json` by hand. Rebuild and re-sign it when publishing
new packages, rotating its validity window, or updating trust information.
An existing version's source commit and archive SHA-256 must remain immutable.
