package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompilerCacheCommandsOnlyRemoveRecognizedObjects(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "aevix", objectCacheSchema)
	location := func() (string, error) { return cache, nil }
	var out bytes.Buffer
	run := func(args ...string) error { out.Reset(); return runCompilerCache(args, &out, location) }
	if err := run("list", "--json"); err != nil || out.String() != "[]\n" {
		t.Fatalf("empty inventory %q (%v)", out.String(), err)
	}
	if _, err := os.Stat(filepath.Dir(cache)); !os.IsNotExist(err) {
		t.Fatal("listing created a cache")
	}
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	keys := []string{strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)}
	touched := []string{keys[1] + ".obj", keys[0] + ".obj", ".entry-during-build", "notes", "wrong.obj"}
	for _, name := range touched {
		if err := os.WriteFile(filepath.Join(cache, name), []byte("object"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	external := filepath.Join(dir, "unrelated.obj")
	if err := os.WriteFile(external, []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(cache, keys[2]+".obj")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(cache, keys[3]+".obj"), 0700); err != nil {
		t.Fatal(err)
	}
	var entries []compilerCacheEntry
	if err := run("list", "--json"); err != nil || json.Unmarshal(out.Bytes(), &entries) != nil ||
		len(entries) != 2 || entries[0].Key != keys[0] || entries[1].Key != keys[1] || entries[0].Bytes != 6 {
		t.Fatalf("inventory %q (%v)", out.String(), err)
	}
	if err := run("info"); err != nil || !strings.Contains(out.String(), "objects: 2\nbytes: 12\n") {
		t.Fatalf("info %q (%v)", out.String(), err)
	}
	if err := run("clean", "--all", "--dry-run"); err != nil || strings.Count(out.String(), "would remove") != 2 {
		t.Fatalf("preview %q (%v)", out.String(), err)
	}
	for _, name := range touched {
		if _, err := os.Stat(filepath.Join(cache, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"clean"}, {"clean", "--key", "../unrelated"}, {"clean", "--all", "--key", keys[0]}, {"clean", "--key", keys[2]}} {
		if err := run(args...); err == nil {
			t.Fatalf("unexpected success for %v", args)
		}
	}
	if err := run("clean", "--key", keys[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(cache, keys[0]+".obj")); !os.IsNotExist(err) {
		t.Fatal("selected object was not removed")
	}
	if got, err := os.Stat(filepath.Join(cache, keys[1]+".obj")); err != nil || got.Size() != 6 {
		t.Fatal("another object was removed")
	}
	if err := run("clean", "--all"); err != nil {
		t.Fatal(err)
	}
	for _, name := range append(touched[2:], keys[2]+".obj", keys[3]+".obj") {
		if _, err := os.Lstat(filepath.Join(cache, name)); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := os.ReadFile(external); err != nil || string(b) != "keep me" {
		t.Fatal("external file changed")
	}
}

func TestCompilerCacheInventoryRejectsRedirectedCache(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "aevix", objectCacheSchema)
	outside := filepath.Join(dir, "other")
	if err := os.MkdirAll(filepath.Dir(cache), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, cache); err != nil {
		t.Fatal(err)
	}
	if err := runCompilerCache([]string{"clean", "--all"}, &bytes.Buffer{}, func() (string, error) { return cache, nil }); err == nil {
		t.Fatal("cache directory symlink accepted")
	}
}
