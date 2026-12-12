package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPackageManagerUsesMatchingToolchain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX fixture")
	}
	for _, installed := range []bool{false, true} {
		t.Run(fmt.Sprintf("installed=%v", installed), func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "toolchain with spaces")
			tools := root
			write := func(path, value string, mode os.FileMode) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(value), mode); err != nil {
					t.Fatal(err)
				}
			}
			if installed {
				tools = filepath.Join(root, "bin")
				write(layoutPath(root), fmt.Sprintf(`{"schema":1,"version":%q,"target":%q}`, releaseVersion, runtime.GOOS+"-"+runtime.GOARCH), 0600)
			}
			write(filepath.Join(tools, "aevix-pm"), "#!/bin/sh\nprintf '<%s>\\n' \"$@\"\nIFS= read -r line\nprintf '%s\\n' \"$line\" >&2\nexit 23\n", 0700)
			t.Setenv("PATH", filepath.Join(root, "not-used"))
			var stdout, stderr bytes.Buffer
			err := runPackageManager(root, []string{"cache", "a b", "--json"}, strings.NewReader("input\n"), &stdout, &stderr)
			var status *exec.ExitError
			if !errors.As(err, &status) || status.ExitCode() != 23 || stdout.String() != "<cache>\n<a b>\n<--json>\n" || stderr.String() != "input\n" {
				t.Fatalf("got %v, stdout %q, stderr %q", err, stdout.String(), stderr.String())
			}
			if err := os.Remove(filepath.Join(tools, "aevix-pm")); err != nil {
				t.Fatal(err)
			}
			if err := runPackageManager(root, nil, nil, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "matching aevix-pm is missing") {
				t.Fatalf("missing companion: %v", err)
			}
		})
	}
}
