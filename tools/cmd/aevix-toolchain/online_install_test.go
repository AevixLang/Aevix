package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestVerifiedStageInvokesManagedInstallerWithoutActivating(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("uses a controlled POSIX installer fixture")
	}
	dir := t.TempDir()
	base := filepath.Join(dir, "lib", "aevix")
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	installer := filepath.Join(base, "installer")
	script := `#!/bin/sh
set -eu
[ "$1" = stage ]
[ "$2" = --prefix ]
[ "$4" = --version ] && [ "$5" = 0.15.0 ]
[ "$6" = --archive ] && [ "$(cat "$7")" = 'verified archive bytes' ]
[ "$8" = --sha256 ] && [ "${10}" = --public-key ] && [ "${12}" = --signature ]
[ "$#" -eq 13 ]
printf '%s\n' "$7"
`
	if err := os.WriteFile(installer, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if exe, err := managedInstaller(base); err != nil || exe != installer {
		t.Fatalf("managed installer = %s (%v)", exe, err)
	}
	content := []byte("verified archive bytes")
	client := &http.Client{Transport: fakeReleaseTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(content)), ContentLength: int64(len(content))}, nil
	})}
	release := releaseAssets{"0.15.0", "linux-amd64", releaseDownloadBase + "/v0.15.0/fixture.tar.gz", fmt.Sprintf("%x", sha256.Sum256(content)), "signature-fixture"}
	key := ed25519.PublicKey(make([]byte, ed25519.PublicKeySize))
	var out bytes.Buffer
	if err := runVerifiedStage(client, base, installer, release, key, &out, &out); err != nil {
		t.Fatalf("stage %v: %s", err, out.String())
	}
	if archive := strings.TrimSpace(out.String()); archive == "" {
		t.Fatal("installer did not receive staged archive")
	} else if _, err := os.Lstat(archive); !os.IsNotExist(err) {
		t.Fatalf("transient archive not removed: %v", err)
	}
	if err := os.Remove(installer); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/bin/sh", installer); err != nil {
		t.Fatal(err)
	}
	if _, err := managedInstaller(base); err == nil {
		t.Fatal("accepted a replacement symlink as managed installer")
	}
}
