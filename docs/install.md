# Install Aevix

macOS ARM64 and Ubuntu 24.04 x86-64 packages are available. macOS still needs an Apple SDK and linker; this is not a notarized package. On Ubuntu some system linker tools and libc development files are required (tested with binutils, GCC and libc6-dev). The package supplies LLVM/Clang, not the OS SDK.

## Aevix 0.16.0: signed component installation

On macOS ARM64 and Ubuntu 24.04 x86-64, use this single shell command:

```sh
(
  set -e
  base=https://github.com/AevixLang/AevixLanguage/releases/download/v0.16.0
  temp=$(mktemp -d)
  trap 'rm -rf "$temp"' EXIT
  curl -fsSL --proto '=https' --proto-redir '=https' "$base/install-aevix.sh" -o "$temp/install.sh"
  curl -fsSL --proto '=https' --proto-redir '=https' "$base/install-aevix.sh.sha256" -o "$temp/sha256"
  read -r expected _ < "$temp/sha256"
  if command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum "$temp/install.sh")
  else
    actual=$(shasum -a 256 "$temp/install.sh")
  fi
  test "${actual%% *}" = "$expected" || { echo 'Aevix installer checksum mismatch' >&2; exit 1; }
  sh "$temp/install.sh" --user
)
```

This installs in `~/.local`. Change `--user` to `--system` to install for every
user. The launcher uses sudo only after checking the downloads. Put
`~/.local/bin` on PATH if needed and run `aevix --version` and `aevix doctor`.

If the exact verified LLVM component is already present, the installer reuses it
and downloads only the compiler. To install without network, download the
matching full bundle, native installer, and signed archive metadata for your
platform from the same [release](https://github.com/AevixLang/AevixLanguage/releases/tag/v0.16.0).
See [verified toolchains](toolchain-versioning.md) for installing another
version, pinning a project, checking updates and rolling back.

## Aevix 0.15.0: signed install

The command is pinned to [Aevix 0.15.0](https://github.com/AevixLang/AevixLanguage/releases/tag/v0.15.0). The launcher checks the installer digest, archive digest and Ed25519 signature. It asks for sudo only for a system installation, after the downloads are verified.

```sh
(set -e; f=$(mktemp); trap 'rm -f "$f"' EXIT; curl -fsSL --proto '=https' --proto-redir '=https' https://github.com/AevixLang/AevixLanguage/releases/download/v0.15.0/install-aevix.sh -o "$f"; if command -v sha256sum >/dev/null 2>&1; then sum=$(sha256sum "$f"); else sum=$(shasum -a 256 "$f"); fi; test "${sum%% *}" = a348520fca5cd43a293f07ef515e522b34e5e4868d3f9eb2bbfcaa671444cb6b || { echo 'Aevix installer checksum mismatch' >&2; exit 1; }; sh "$f" --user)
```

This installs into `~/.local` without sudo. Put `~/.local/bin` on PATH. Use `--system` instead for a system installation. Run `aevix --version` and `aevix doctor` after installation.

## Aevix 0.14.0

The [0.14.0 release](https://github.com/AevixLang/AevixLanguage/releases/tag/v0.14.0) publishes the two binary archives, their SHA-256 files, and the native installers. It does not publish a signed shell launcher. The signed one-command installations on this page are pinned and do **not** install 0.14.0.

If you need to install 0.14.0 without the launcher, use the [source build instructions for the v0.14.0 tag](https://github.com/AevixLang/AevixLanguage/tree/v0.14.0#global-install) after installing the [build prerequisites](https://github.com/AevixLang/AevixLanguage/tree/v0.14.0#prerequisites). From that checked-out tag, `python3 bootstrap.py --install-cli` builds the compiler and links it in `~/.local/bin`. These links depend on the checkout. Run `aevix --version` and check for `0.14.0`.

## Signed one-command install: Aevix 0.13.0 only

This versioned command verifies the launcher before it runs. The launcher checks both download hashes and the signed archive. System installation uses sudo only after download and verification.

```sh
(set -e; f=$(mktemp); trap 'rm -f "$f"' EXIT; curl -fsSL --proto '=https' --proto-redir '=https' https://github.com/AevixLang/AevixLanguage/releases/download/v0.13.0/install-aevix.sh -o "$f"; if command -v sha256sum >/dev/null 2>&1; then sum=$(sha256sum "$f"); else sum=$(shasum -a 256 "$f"); fi; test "${sum%% *}" = 8d999071a0e7e51d1f5a442c3cf89362ebc15a998c568c0a865cc1739db8468b || { echo 'Aevix installer checksum mismatch' >&2; exit 1; }; sh "$f" --system)
```

Replace `--system` with `--user` for a personal install; make sure `~/.local/bin` is on PATH. Check the result with `aevix --version` and `aevix doctor`.

## Verify the release key

[Published Ed25519 public key](keys/aevix-release-ed25519.pub.pem). Its DER SHA-256 fingerprint is `2e1eb4da22096da3af939f699180133144fef7b095c3982020f46d59bbd6db2d`.
