package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReleasePackageIsReproducibleAndOnlyIncludesSource(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "source")
	for _, sub := range []string{"math", "target", "lib/vendor/hidden", ".local"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		"aevix.toml":              "[package]\nname = \"stats\"\nversion = \"1.2.0\"\n",
		"README.md":               "Stats for Aevix.\n",
		"LICENSE":                 "Test fixture license.\n",
		"math/lib.aev":            "pub func calc(): int { return 42; }\n",
		"target/cached.aev":       "excluded",
		"lib/vendor/hidden/a.aev": "excluded",
		".local/private.aev":      "excluded",
		"native.o":                "excluded", "aevix.lock": "excluded",
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	first, second := filepath.Join(dir, "first.tar.gz"), filepath.Join(root, "aevix-package.tar.gz")
	if err := packReleaseProject(root, first, &out); err != nil {
		t.Fatal(err)
	}
	for name := range files {
		path := filepath.Join(root, name)
		if err := os.Chtimes(path, time.Unix(100, 0), time.Unix(300, 0)); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := packReleaseProject(root, second, &out); err != nil {
		t.Fatal(err)
	}
	a, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(second)
	if err != nil || !bytes.Equal(a, b) || !strings.Contains(out.String(), fmt.Sprintf("%x", sha256.Sum256(a))) {
		t.Fatalf("repacking changed the signed bytes or reported a wrong digest: %s (%v)", out.String(), err)
	}
	if err := packReleaseProject(root, second, &out); err == nil {
		t.Fatal("overwrote prior publication")
	}
	extracted := filepath.Join(dir, "extracted")
	if err := os.Mkdir(extracted, 0700); err != nil {
		t.Fatal(err)
	}
	if err := unpackTarball(second, extracted); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"aevix.toml", "README.md", "LICENSE", "math/lib.aev"} {
		data, err := os.ReadFile(filepath.Join(extracted, name))
		if err != nil || string(data) != files[name] {
			t.Fatalf("missing / changed tracked package file %s: %v", name, err)
		}
	}
	for _, name := range []string{"target", "lib", "aevix.lock", ".local", "native.o", "aevix-package.tar.gz"} {
		if _, err := os.Lstat(filepath.Join(extracted, name)); !os.IsNotExist(err) {
			t.Fatalf("unwanted file shipped: %s (%v)", name, err)
		}
	}
	if err := os.Remove(filepath.Join(root, "LICENSE")); err != nil {
		t.Fatal(err)
	}
	if err := packReleaseProject(root, filepath.Join(dir, "no-license.tar.gz"), &out); err == nil {
		t.Fatal("pack allowed publication without license")
	}
}
