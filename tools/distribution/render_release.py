#!/usr/bin/env python3
"""Render one version-pinned launcher and a Homebrew formula, without publishing."""
import argparse
import hashlib
import json
from pathlib import Path
import re

TARGETS = ("darwin-arm64", "linux-amd64")
GITHUB = "https://github.com/AevixLang/AevixLanguage/releases/download"


def digest(file):
    with file.open("rb") as f:
        digest = hashlib.sha256()
        for block in iter(lambda: f.read(1024 * 1024), b""):
            digest.update(block)
        return digest.hexdigest()


def valid(value, length):
    return isinstance(value, str) and len(value) == length and re.fullmatch("[0-9a-f]+", value)


def split_install_steps(version, pubkey):
    return r"""mode=$1
download() {
  curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --output "$2" "$base/$1"
}
verify_file() {
  if [ "$(hash_file "$1")" != "$2" ]; then
    printf '%s\n' 'Aevix download failed SHA-256 verification' >&2
    exit 1
  fi
}
download "aevix-install-$target" "$work/installer"
verify_file "$work/installer" "$installer_hash"
chmod 700 "$work/installer"
download "aevix-components-$target.json" "$work/components.json"
download "components-$target.ed25519" "$work/components.sig"
component_signature=$(od -An -v -tx1 "$work/components.sig" | tr -d '[:space:]')
if [ "${#component_signature}" -ne 128 ]; then
  printf '%s\n' 'Invalid Aevix component signature length' >&2
  exit 1
fi
set -- --version @VERSION@ --components "$work/components.json" \
  --component-signature "$component_signature" --public-key @PUBKEY@
if [ "$mode" = --system ]; then set -- --system "$@"; fi
"$work/installer" component-plan --plan-lines "$@" > "$work/plan"
{
    read -r core_tag core_asset core_hash core_extra
    read -r llvm_tag llvm_asset llvm_hash need_llvm llvm_extra
} < "$work/plan"
if [ "$core_tag" != core ] || [ "$llvm_tag" != llvm ] || [ -n "$core_extra$llvm_extra" ]; then
  printf '%s\n' 'Invalid signed Aevix download plan' >&2
  exit 1
fi
download "$core_asset" "$work/core.tar.gz"
verify_file "$work/core.tar.gz" "$core_hash"
set -- "$@" --core "$work/core.tar.gz"
case "$need_llvm" in
  true)
    download "$llvm_asset" "$work/llvm.tar.gz"
    verify_file "$work/llvm.tar.gz" "$llvm_hash"
    set -- "$@" --llvm "$work/llvm.tar.gz"
    ;;
  false) ;;
  *) exit 1 ;;
esac
if [ "$mode" = --system ]; then
  sudo "$work/installer" install-components "$@"
else
  "$work/installer" install-components "$@"
fi
""".replace("@VERSION@", version).replace("@PUBKEY@", pubkey)


def render_launcher(version, pubkey, rows, components=False):
    cases = "\n".join(
        f"  {t}) bundle_hash={a}; installer_hash={i}; signature={s} ;;"
        for t, (a, i, s) in rows.items()
    )
    preflight = f'''#!/bin/sh
# Generated for Aevix {version}. Verify this launcher's SHA-256 before running it.
set -eu
if [ "$#" -ne 1 ] || {{ [ "$1" != "--system" ] && [ "$1" != "--user" ]; }}; then
  printf '%s\\n' 'usage: install-aevix.sh --system|--user' >&2
  exit 2
fi
platform=$(uname -s)-$(uname -m)
case "$platform" in
  Darwin-arm64) target=darwin-arm64 ;;
  Linux-x86_64) target=linux-amd64 ;;
  *) printf 'Aevix {version} is not available for %s\\n' "$platform" >&2; exit 1 ;;
esac
case "$target" in
{cases}
esac
if [ "$(id -u)" -eq 0 ]; then
  printf '%s\\n' 'Run this launcher as a normal user; it uses sudo only for --system.' >&2
  exit 1
fi
hash_file() {{
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d ' ' -f 1
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | cut -d ' ' -f 1
  else
    printf '%s\\n' 'sha256sum or shasum required' >&2
    return 1
  fi
}}
work=$(mktemp -d "${{TMPDIR:-/tmp}}/aevix-install.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
base={GITHUB}/v{version}
'''
    if components:
        return preflight + split_install_steps(version, pubkey)
    return preflight + f'''
curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \\
  --output "$work/installer" "$base/aevix-install-$target"
curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \\
  --output "$work/bundle.tar.gz" "$base/aevix-{version}-$target.tar.gz"
if [ "$(hash_file "$work/installer")" != "$installer_hash" ] ||
   [ "$(hash_file "$work/bundle.tar.gz")" != "$bundle_hash" ]; then
  printf '%s\\n' 'Aevix download failed SHA-256 verification' >&2
  exit 1
fi
chmod 700 "$work/installer"
if [ "$1" = "--system" ]; then
  set -- sudo "$work/installer" install --system
else
  set -- "$work/installer" install
fi
"$@" --archive "$work/bundle.tar.gz" --sha256 "$bundle_hash" \\
  --version {version} --public-key {pubkey} --signature "$signature"
'''


def formula(version, sha256):
    return f'''class Aevix < Formula
  desc "Ahead-of-time compiled systems programming language"
  homepage "https://github.com/AevixLang/AevixLanguage"
  url "{GITHUB}/v{version}/aevix-{version}-darwin-arm64.tar.gz"
  version "{version}"
  sha256 "{sha256}"

  depends_on :macos
  depends_on arch: :arm64

  def install
    libexec.install "bin", "libexec", "share"
    %w[aevix aevix-pm aevix-family].each do |tool|
      bin.install_symlink libexec/"bin"/tool
    end
  end

  test do
    (testpath/"hello.aev").write("print 42;\\n")
    assert_equal "Aevix {version}", shell_output("#{{bin}}/aevix --version").strip
    assert_equal "42", shell_output("#{{bin}}/aevix run hello.aev").strip
  end
end
'''


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--version", required=True)
    p.add_argument("--assets", type=Path, required=True)
    p.add_argument("--signed", type=Path, required=True,
                   help="JSON object with public_key and per-target signatures")
    p.add_argument("--out", type=Path, required=True)
    p.add_argument("--components", action="store_true",
                   help="render the signed split bootstrap for a release with component assets")
    a = p.parse_args()
    if not re.fullmatch(r"\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?", a.version, re.ASCII):
        p.error("invalid version")
    signed = json.loads(a.signed.read_text())
    key = signed["public_key"]
    if not valid(key, 64):
        p.error("bad Ed25519 public key")
    rows = {}
    for target in TARGETS:
        sig = signed["signatures"][target]
        if not valid(sig, 128):
            p.error(f"invalid signature encoding for {target}")
        rows[target] = (
            digest(a.assets / f"aevix-{a.version}-{target}.tar.gz"),
            digest(a.assets / f"aevix-install-{target}"),
            sig,
        )
    a.out.mkdir()
    (a.out / "install-aevix.sh").write_text(render_launcher(a.version, key, rows, a.components))
    (a.out / "aevix.rb").write_text(formula(a.version, rows["darwin-arm64"][0]))


if __name__ == "__main__":
    main()
