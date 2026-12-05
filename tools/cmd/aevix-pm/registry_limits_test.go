package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRegistryTransferStopsAfterLimitAndCleansStage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		_, _ = w.Write([]byte("ten bytes!"))
	}))
	defer server.Close()
	parent := t.TempDir()
	target := filepath.Join(parent, "pkg")
	err := fetchRegistryTarball(registryHTTPClient, server.URL, target, 8)
	if err == nil || !strings.Contains(err.Error(), "archive exceeds 8 bytes") {
		t.Fatalf("expected chunked response to exceed the limit, got %v", err)
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected stage leftovers: %v, %v", entries, err)
	}
}

func TestRegistryTransferTimesOutWhileReadingBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	client := &http.Client{Timeout: 250 * time.Millisecond}
	target := filepath.Join(t.TempDir(), "pkg")
	err := fetchRegistryTarball(client, server.URL, target, 1024)
	var timeout net.Error
	if err == nil || !strings.Contains(err.Error(), "read registry archive") || !errors.As(err, &timeout) || !timeout.Timeout() {
		t.Fatalf("expected archive body timeout, got %v", err)
	}
	if entries, err := os.ReadDir(filepath.Dir(target)); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected stage leftovers: %v, %v", entries, err)
	}
}

func TestRegistryExpandedLimitAndValidArchive(t *testing.T) {
	stage := t.TempDir()
	src := filepath.Join(stage, "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "lib.aev"), bytes.Repeat([]byte(" "), 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(stage, "pkg.tar.gz")
	if err := packTarball(src, archive); err != nil {
		t.Fatal(err)
	}
	err := unpackBoundedTarball(archive, filepath.Join(stage, "limited"), 1024)
	if err == nil || !strings.Contains(err.Error(), "expanded package exceeds") {
		t.Fatalf("expected expanded archive limit, got %v", err)
	}
	if err := unpackBoundedTarball(archive, filepath.Join(stage, "valid"), 8192); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(archive, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("invalid gzip trailing data"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	err = unpackBoundedTarball(archive, filepath.Join(stage, "invalid"), 8192)
	if err == nil || !strings.Contains(err.Error(), "finish gzip archive") {
		t.Fatalf("expected broken gzip to be rejected, got %v", err)
	}
}

func TestHTTPRegistryFailedReAddPreservesPackageAndPins(t *testing.T) {
	const pkg, version = "numbers", "1.2.3"
	project := makeProject(t)
	if err := cmdInit([]string{"app"}); err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	archive := filepath.Join(source, "numbers.tar.gz")
	if err := packTarball(makeDepDir(t, source, pkg, version), archive); err != nil {
		t.Fatal(err)
	}

	var oversized atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/packages/" + pkg:
			fmt.Fprintf(w, "{\"versions\":[%q]}", version)
		case "/packages/" + pkg + "/versions/" + version:
			if oversized.Load() {
				w.Header().Set("Content-Length", fmt.Sprint(registryDownloadLimit+1))
				w.WriteHeader(http.StatusOK)
				return
			}
			http.ServeFile(w, r, archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	args := []string{pkg, "--registry", server.URL}
	if err := cmdAdd(args); err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(project, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	manifest, lock := read(manifestName), read(lockName)
	dest := filepath.Join(project, "lib", pkg)
	checksum, err := checksumDir(dest)
	if err != nil {
		t.Fatal(err)
	}

	oversized.Store(true)
	err = cmdAdd(args)
	if err == nil || !strings.Contains(err.Error(), "registry archive exceeds") {
		t.Fatalf("expected oversized archive rejection, got %v", err)
	}
	if err := verifyRegistryChecksum(dest, checksum); err != nil {
		t.Fatalf("previous package changed: %v", err)
	}
	if !bytes.Equal(manifest, read(manifestName)) || !bytes.Equal(lock, read(lockName)) {
		t.Fatal("failed registry re-add changed the manifest or lock")
	}
	if entries, err := os.ReadDir(filepath.Dir(dest)); err != nil || len(entries) != 1 || entries[0].Name() != pkg {
		t.Fatalf("unexpected staging leftovers: %v, %v", entries, err)
	}
}
