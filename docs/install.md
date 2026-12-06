# Install Aevix

macOS ARM64 and Ubuntu 24.04 x86-64 packages are available. macOS still needs an Apple SDK and linker; this is not a notarized package. On Ubuntu some system linker tools and libc development files are required (tested with binutils, GCC and libc6-dev). The package supplies LLVM/Clang, not the OS SDK. The versioned command verifies the launcher before it runs; the launcher checks both download hashes and the signed archive. System installation uses sudo only after download and verification.

```sh
(set -e; f=$(mktemp); trap 'rm -f "$f"' EXIT; curl -fsSL --proto '=https' --proto-redir '=https' https://github.com/AevixLang/Aevix/releases/download/v0.12.0/install-aevix.sh -o "$f"; if command -v sha256sum >/dev/null 2>&1; then sum=$(sha256sum "$f"); else sum=$(shasum -a 256 "$f"); fi; test "${sum%% *}" = 773609bf3e521570c5d415b6a7a053e1352059b5c0a9b681fa1497836ed21770 || { echo 'Aevix installer checksum mismatch' >&2; exit 1; }; sh "$f" --system)
```

Replace `--system` with `--user` for a personal install; make sure `~/.local/bin` is on PATH. Check the result with `aevix --version` and `aevix doctor`.

## Verify the release key

[Published Ed25519 public key](keys/aevix-release-ed25519.pub.pem). Its DER SHA-256 fingerprint is `2e1eb4da22096da3af939f699180133144fef7b095c3982020f46d59bbd6db2d`.
