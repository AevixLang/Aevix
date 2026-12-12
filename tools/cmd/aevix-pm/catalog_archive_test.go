package main

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type catalogTestTransport func(*http.Request) (*http.Response, error)

func (f catalogTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestVerifiedCatalogStageChecksArchiveBeforeInstalling(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "source")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{
		"aevix.toml": "[package]\nname = \"stats\"\nversion = \"1.2.0\"\n",
		"README.md":  "Stats", "LICENSE": "fixture",
		"lib.aev": "pub func calc(): int { return 42; }\n",
	} {
		if err := os.WriteFile(filepath.Join(project, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	makeArchive := func(name string) ([]byte, string) {
		t.Helper()
		archive := filepath.Join(dir, name)
		hash, err := writeReproduciblePackage(project, archive)
		if err != nil {
			t.Fatal(err)
		}
		contents, err := os.ReadFile(archive)
		if err != nil {
			t.Fatal(err)
		}
		return contents, hash
	}
	archive, digest := makeArchive("first.tar.gz")
	release := catalogRelease{Name: "owner/stats", Version: "1.2.0", ArchiveSHA: digest}
	client := &http.Client{Transport: catalogTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != release.archiveURL() {
			t.Fatalf("unexpected archive address: %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(archive)), ContentLength: int64(len(archive))}, nil
	})}
	target := filepath.Join(dir, "stage")
	if err := stageCatalogArchive(client, release, target); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(target, "lib.aev")); err != nil || !bytes.Contains(data, []byte("return 42;")) {
		t.Fatalf("source stage %q (%v)", data, err)
	}
	if err := stageCatalogArchive(client, release, target); err == nil {
		t.Fatal("overwrote a previously staged package")
	}
	refuse := func(reason string) {
		t.Helper()
		bad := filepath.Join(dir, "bad-stage")
		if err := stageCatalogArchive(client, release, bad); err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("expected %q, got %v", reason, err)
		}
		if _, err := os.Lstat(bad); !os.IsNotExist(err) {
			t.Fatalf("invalid archive left a package behind: %v", err)
		}
	}
	release.ArchiveSHA = strings.Repeat("a", 64)
	refuse("checksum does not match")
	if err := os.WriteFile(filepath.Join(project, "native.o"), []byte("opaque native bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	archive, release.ArchiveSHA = makeArchive("with-binary.tar.gz")
	refuse("non-source file")
	if err := os.Remove(filepath.Join(project, "native.o")); err != nil {
		t.Fatal(err)
	}
	release.Name = "other/not-stats"
	archive, release.ArchiveSHA = makeArchive("wrong-repository.tar.gz")
	refuse("source manifest does not match")
}
