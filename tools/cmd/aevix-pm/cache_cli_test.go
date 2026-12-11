package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackageCacheCLI(t *testing.T) {
	workspace := t.TempDir()
	cache := filepath.Join(workspace, "cache")
	project := filepath.Join(workspace, "project", "lib")
	t.Setenv("AEVIX_CACHE_DIR", cache)
	put := func(path, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	assert := func(path, value string) {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil || string(b) != value {
			t.Fatalf("%s = %q, %v; want %q", path, b, err, value)
		}
	}
	first := cacheEntryName("alpha", "1.2.3", "")
	second := "verified-beta-" + strings.Repeat("a", 64)
	alpha := "[package]\nname = \"alpha\"\nversion = \"1.2.3\"\n"
	beta := "[package]\nname = \"beta\"\nversion = \"2.0.0\"\n"
	put(filepath.Join(cache, first, manifestName), alpha)
	legacyStage := filepath.Join(cache, first+"-pending.tmp", manifestName)
	put(legacyStage, alpha)
	put(filepath.Join(cache, second, manifestName), beta)
	put(filepath.Join(cache, "unrelated", "keep.txt"), "keep")
	put(filepath.Join(project, "alpha", manifestName), alpha)
	if err := os.Symlink(filepath.Join(project, "alpha"), filepath.Join(cache, first+"-alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(cache, first+"-linked"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(project, "alpha", manifestName), filepath.Join(cache, first+"-linked", manifestName)); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := runCacheCLI(args, &out)
		return out.String(), err
	}
	listing, err := run("list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var entries []cacheInventoryEntry
	if err := json.Unmarshal([]byte(listing), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0] != (cacheInventoryEntry{Key: first, Name: "alpha", Version: "1.2.3", Layout: "legacy"}) ||
		entries[1] != (cacheInventoryEntry{Key: second, Name: "beta", Version: "2.0.0", Layout: "content-addressed"}) {
		t.Fatalf("unexpected inventory: %#v", entries)
	}
	for _, args := range [][]string{{"clean"}, {"clean", "--key", "../project"}, {"clean", "--key", first + "-alias"}, {"clean", "--key", first + "-linked"}, {"clean", "--all", "--key", first}} {
		if _, err := run(args...); err == nil {
			t.Fatalf("accepted unsafe or ambiguous command %v", args)
		}
	}
	preview, err := run("clean", "--key", first, "--dry-run")
	if err != nil || preview != "would remove "+first+"\n" {
		t.Fatalf("preview: %q, %v", preview, err)
	}
	assert(filepath.Join(cache, first, manifestName), alpha)
	if _, err := run("clean", "--key", first); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(cache, first)); !os.IsNotExist(err) {
		t.Fatalf("entry not removed: %v", err)
	}
	assert(filepath.Join(cache, second, manifestName), beta)
	if _, err := run("clean", "--all"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(cache, second)); !os.IsNotExist(err) {
		t.Fatalf("bulk entry not removed: %v", err)
	}
	assert(filepath.Join(project, "alpha", manifestName), alpha)
	assert(legacyStage, alpha)
	assert(filepath.Join(cache, "unrelated", "keep.txt"), "keep")
	linkedRoot := filepath.Join(workspace, "linked-cache")
	if err := os.Symlink(cache, linkedRoot); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AEVIX_CACHE_DIR", linkedRoot)
	if _, err := run("clean", "--all"); err == nil {
		t.Fatal("accepted symlink as cache root")
	}
	assert(filepath.Join(cache, "unrelated", "keep.txt"), "keep")
}
