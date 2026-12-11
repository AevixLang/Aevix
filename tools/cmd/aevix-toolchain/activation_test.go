package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSmokeToolchainMustCompileAndRunTheExpectedProgram(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("uses POSIX fixture")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "aevix fixture")
	script := `#!/bin/sh
set -eu
[ "$HOME" = "$PWD" ] && [ "$AEVIX_OBJECT_CACHE" = 0 ]
if [ "$1" = --version ]; then
    echo 'Aevix 0.16.0'
    exit 0
fi
[ "$1" = build ] && [ "$2" = -o ] && [ "$3" = ./probe ]
[ -f aevix.toml ]
[ "$(cat main.aev)" = 'print 42;' ]
printf '%s\n' '#!/bin/sh' 'echo 42' > probe
chmod 700 probe
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := smokeToolchain(path, "0.16.0"); err != nil {
		t.Fatal(err)
	}
	if err := smokeToolchain(path, "0.15.0"); err == nil {
		t.Fatal("accepted the wrong compiler version")
	}
	if err := os.WriteFile(path, []byte(strings.Replace(script, "'echo 42'", "'echo 43'", 1)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := smokeToolchain(path, "0.16.0"); err == nil {
		t.Fatal("accepted a compiler that produced incorrect output")
	}
}
