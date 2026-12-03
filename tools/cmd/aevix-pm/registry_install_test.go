package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegistryReinstallPreservesPreviousOnFailure(t *testing.T) {
	const name, version = "mathkit", "1.2.3"
	for _, kind := range []string{"directory", "http"} {
		t.Run(kind, func(t *testing.T) {
			root := makeProject(t)
			const module = "lib.aev"
			var previous = []byte("func f(): int { return 7; }\n")
			var update = []byte("func f(): int { return 9; }\n")
			target := filepath.Join(root, "lib", name)
			if err := os.MkdirAll(target, 0o755); err != nil {
				t.Fatal(err)
			}
			write := func(p string, b []byte) {
				t.Helper()
				if err := os.WriteFile(p, b, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			assertContent := func(dir string, want []byte) {
				t.Helper()
				got, err := os.ReadFile(filepath.Join(dir, module))
				if err != nil || string(got) != string(want) {
					t.Fatalf("%s: got %q, err=%v; want %q", dir, got, err, want)
				}
			}
			write(filepath.Join(target, module), previous)
			registry := t.TempDir()
			stagingSource := t.TempDir()
			pkgDir := makeDepDir(t, stagingSource, name, version)
			write(filepath.Join(pkgDir, module), update)
			checksum, err := checksumDir(pkgDir)
			if err != nil {
				t.Fatal(err)
			}
			var source string
			var publish func()
			var stopRegistry func()
			if kind == "directory" {
				source = "registry+file+" + registry
				stopRegistry = func() {
					if err := os.Rename(registry, registry+".offline"); err != nil {
						t.Fatal(err)
					}
				}
				publish = func() {
					t.Helper()
					if err := copyTree(pkgDir, filepath.Join(registry, name, "versions", version)); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				archive := filepath.Join(registry, "package.tar.gz")
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != "/packages/"+name+"/versions/"+version {
						http.NotFound(w, r)
						return
					}
					http.ServeFile(w, r, archive)
				}))
				t.Cleanup(server.Close)
				stopRegistry = server.Close
				source = "registry+http+" + server.URL
				publish = func() {
					t.Helper()
					if err := packTarball(pkgDir, archive); err != nil {
						t.Fatal(err)
					}
				}
			}
			cache := t.TempDir()
			t.Setenv("AEVIX_CACHE_DIR", cache)
			writePinned := func(pinned string) {
				t.Helper()
				lock := &Lock{Name: "app", Version: "1.0.0", Dependencies: map[string]LockDep{
					name: {Version: version, Rev: version, Path: "lib/" + name, Source: source, Checksum: pinned},
				}}
				if err := writeLock(root, lock); err != nil {
					t.Fatal(err)
				}
			}
			assertClean := func() {
				t.Helper()
				entries, err := os.ReadDir(filepath.Dir(target))
				if err != nil || len(entries) != 1 || entries[0].Name() != name {
					t.Fatalf("unexpected install staging leftovers: %v, %v", entries, err)
				}
			}
			assertNoCache := func() {
				t.Helper()
				entries, err := os.ReadDir(cache)
				if err != nil || len(entries) != 0 {
					t.Fatalf("failed install wrote cache: %v, %v", entries, err)
				}
			}

			writePinned(checksum)
			if err := cmdInstall(nil); err == nil {
				t.Fatal("expected lookup failure before package publication")
			}
			assertContent(target, previous)
			assertClean()
			assertNoCache()

			// Simulate a registry copy changing after a lock had been written.
			write(filepath.Join(pkgDir, module), []byte("func f(): int { return 2; }\n"))
			publish()
			if err := cmdInstall(nil); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
				t.Fatalf("expected checksum mismatch, got %v", err)
			}
			assertContent(target, previous)
			assertClean()
			assertNoCache()

			write(filepath.Join(pkgDir, module), update)
			publish()
			if err := cmdInstall(nil); err != nil {
				t.Fatalf("install valid replacement: %v", err)
			}
			assertContent(target, update)
			assertClean()
			cached, err := cacheEntryPath(name, version+"-sha256-"+strings.TrimPrefix(checksum, "sha256:"), "")
			if err != nil {
				t.Fatal(err)
			}
			assertContent(cached, update)
			stopRegistry()
			if err := os.RemoveAll(target); err != nil {
				t.Fatal(err)
			}
			if err := cmdInstall(nil); err != nil {
				t.Fatalf("restore from verified offline cache: %v", err)
			}
			assertContent(target, update)
			assertClean()
		})
	}
}
