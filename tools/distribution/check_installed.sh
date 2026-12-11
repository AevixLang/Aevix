#!/bin/sh
# Consume a built archive from a clean directory, never a compiler checkout.
set -eu
if [ "$#" -lt 4 ] || [ "$#" -gt 5 ]; then
    printf '%s\n' 'usage: check_installed.sh INSTALLER ARCHIVE SHA256 VERSION [REPORT_FIXTURES_ROOT]' >&2
    exit 2
fi
installer=$(cd "$(dirname "$1")" && printf '%s/%s\n' "$(pwd -P)" "$(basename "$1")")
archive=$(cd "$(dirname "$2")" && printf '%s/%s\n' "$(pwd -P)" "$(basename "$2")")
hash=$3
version=$4
report_root=${5:-}
smoke_public=${AEVIX_SMOKE_PUBLIC_KEY:-}
smoke_signature=${AEVIX_SMOKE_SIGNATURE:-}
if { [ -n "$smoke_public" ] && [ -z "$smoke_signature" ]; } ||
   { [ -z "$smoke_public" ] && [ -n "$smoke_signature" ]; }; then
    printf '%s\n' 'Both disposable signature fields are required for signed smoke testing' >&2
    exit 2
fi
set --
if [ -n "$smoke_public" ]; then
    set -- --public-key "$smoke_public" --signature "$smoke_signature"
fi
if [ -n "$report_root" ]; then
    report_root=$(cd "$report_root" && pwd -P)
    report_python=$(command -v python3)
    test -n "$report_python"
fi
t=$(mktemp -d "${TMPDIR:-/tmp}/aevix-consumer.XXXXXXXX")
t=$(cd "$t" && pwd -P)
trap 'rm -rf "$t"' EXIT
trap 'exit 1' HUP INT TERM
prefix="$t/установленный Aevix"
mkdir -p "$t/home" "$t/проект с пробелами"
cd "$t/проект с пробелами"
unset SDKROOT DYLD_LIBRARY_PATH DYLD_FALLBACK_LIBRARY_PATH LD_LIBRARY_PATH
HOME="$t/home"
XDG_CACHE_HOME="$HOME/.cache"
PATH="$prefix/bin:/usr/bin:/bin"
export HOME XDG_CACHE_HOME PATH
"$installer" install --prefix "$prefix" --archive "$archive" --sha256 "$hash" --version "$version" "$@"
test "$(aevix --version)" = "Aevix $version"
if [ -n "$smoke_public" ]; then
    installed=$(readlink "$prefix/lib/aevix/current")
    invalid=$(printf '%0128d' 0)
    if "$installer" install --prefix "$prefix" --archive "$archive" --sha256 "$hash" \
        --version "$version" --public-key "$smoke_public" --signature "$invalid" >invalid.log 2>&1; then
        printf '%s\n' 'The installer accepted an invalid signature' >&2
        exit 1
    fi
    grep -F 'release signature does not match' invalid.log
    head -c 8192 "$archive" >"$t/truncated.tar.gz"
    if "$installer" install --prefix "$prefix" --archive "$t/truncated.tar.gz" \
        --sha256 "$hash" --version "$version" "$@" >invalid.log 2>&1; then
        printf '%s\n' 'The installer accepted a truncated package' >&2
        exit 1
    fi
    grep -F 'archive does not match the expected SHA-256' invalid.log
    test "$(readlink "$prefix/lib/aevix/current")" = "$installed"
    printf '%s\n' 'Disposable signature accepted and bad signature rejected without changing the install'
fi
aevix doctor
cat > main.aev <<'AEV'
import "std:math";
print 42;
AEV
aevix check main.aev
test "$(aevix run main.aev)" = 42
cat > aevix.toml <<'TOML'
[package]
name = "installed_smoke"
version = "0.1.0"
[build]
entry = "main.aev"
[test]
files = ["main.aev"]
TOML
aevix test
aevix build -o "./hello"
test "$(./hello)" = 42
printf 'print missing;\n' > bad.aev
if aevix check bad.aev >out.log 2>err.log; then
    printf '%s\n' 'Unresolved symbol was accepted' >&2
    exit 1
fi
grep -F 'undefined variable' err.log
test -x "$prefix/bin/aevix-pm"
test -x "$prefix/bin/aevix-family"
if [ -x "$prefix/lib/aevix/versions/$version/bin/aevix-toolchain" ]; then
    test -x "$prefix/lib/aevix/installer"
    test "$(aevix toolchain list)" = "$version (default)"
    test "$(aevix toolchain which)" = "$prefix/lib/aevix/versions/$version/bin/aevix"
    test "$(aevix "+$version" run main.aev)" = 42
    (mkdir src && cd src && aevix toolchain pin "$version")
    test "$(cat .aevix-version)" = "$version"
    test "$(aevix run main.aev)" = 42
    printf '%s\n' 99.99.99 > .aevix-version
    if aevix run main.aev >out.log 2>err.log; then
        printf '%s\n' 'Unavailable project version fell back to the default' >&2
        exit 1
    fi
    grep -F '99.99.99 selected by' err.log
    test "$(aevix "+$version" run main.aev)" = 42
    rm .aevix-version
fi
if [ -n "$report_root" ]; then
    "$report_python" "$report_root/examples/acceptance/test_report.py"         --aevix "$prefix/bin/aevix" --aevix-pm "$prefix/bin/aevix-pm"
    "$report_python" "$report_root/examples/aevix-backup/test_backup.py" --aevix "$prefix/bin/aevix" --aevix-pm "$prefix/bin/aevix-pm"
    "$report_python" "$report_root/tools/distribution/test_installed_object_cache.py" --aevix "$prefix/bin/aevix"
fi
"$installer" install --prefix "$prefix" --archive "$archive" --sha256 "$hash" --version "$version" "$@"
"$installer" uninstall --prefix "$prefix"
test ! -e "$prefix/bin/aevix"
test -f main.aev
printf '%s\n' 'Installed toolchain smoke checks passed'
