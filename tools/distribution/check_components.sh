#!/bin/sh
# Native independent consumer check for the signed split bundle.
set -eu
if [ "$#" -ne 5 ]; then
    printf '%s\n' 'usage: check_components.sh INSTALLER ASSETS VERSION TARGET FULL_SHA256' >&2
    exit 2
fi
installer=$(cd "$(dirname "$1")" && printf '%s/%s\n' "$(pwd -P)" "$(basename "$1")")
assets=$(cd "$2" && pwd -P)
version=$3 target=$4 full_sha=$5
metadata="$assets/aevix-components-$target.json"
read -r key signature < "$assets/ci-disposable-component-signature.txt"
python=$(command -v python3)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/aevix-split-consumer.XXXXXXXX")
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
mkdir "$tmp/clean HOME" "$tmp/project"
export HOME="$tmp/clean HOME" XDG_CACHE_HOME="$tmp/cache"
unset SDKROOT DYLD_LIBRARY_PATH DYLD_FALLBACK_LIBRARY_PATH LD_LIBRARY_PATH
prefix="$tmp/managed toolchains"
cd "$tmp/project"
core="$assets/aevix-$version-$target-core.tar.gz"
llvm=$("$python" -c 'import json,sys; print(json.load(open(sys.argv[1]))["llvm"]["asset"])' "$metadata")
case "$llvm" in aevix-llvm-"$target"-*.tar.gz) ;; *) exit 1 ;; esac
set -- --prefix "$prefix" --version "$version" --components "$metadata" --component-signature "$signature" --public-key "$key"
"$installer" component-plan "$@" > plan.json
"$python" -c 'import json,sys; d=json.load(open("plan.json")); assert d["need_llvm"] and d["full_sha256"]==sys.argv[1]' "$full_sha"
test ! -e "$prefix"
"$installer" install-components "$@" --core "$core" --llvm "$assets/$llvm"
cli="$prefix/bin/aevix"
test "$("$cli" --version)" = "Aevix $version"
test "$(cat "$prefix/lib/aevix/versions/$version/.archive-sha256")" = "$full_sha"
printf 'import "std:math";\nprint 42;\n' > main.aev
test "$("$cli" run main.aev)" = 42
"$installer" component-plan "$@" > plan.json
"$python" -c 'import json; d=json.load(open("plan.json")); assert not d["need_llvm"]'
"$installer" stage-components "$@" --core "$core"
test "$("$cli" "+$version" run main.aev)" = 42
printf '%s\n' 'Signed split toolchain compiled a native program and its second plan needs no LLVM download.'
