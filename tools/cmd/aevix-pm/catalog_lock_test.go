package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogLockBindingDistinguishesOwnersAndTwoDigests(t *testing.T) {
	pin := LockDep{
		Version: "1.2.0", Source: "catalog+github+owner/data", Rev: strings.Repeat("a", 40),
		Checksum:   "sha256:" + strings.Repeat("b", 64),
		ArchiveSHA: strings.Repeat("c", 64), Publisher: "verified",
	}
	if err := validCatalogLockBinding("catalog:owner/data", pin); err != nil {
		t.Fatal(err)
	}
	for _, disallowed := range []string{"catalog:other/data", "catalog:Owner/Data", "https://github.com/owner/data"} {
		if err := validCatalogLockBinding(disallowed, pin); err == nil {
			t.Fatalf("accepted dependency declaration %q", disallowed)
		}
	}
	for _, adjust := range []func(*LockDep){
		func(p *LockDep) { p.Checksum = "" },
		func(p *LockDep) { p.ArchiveSHA = "" },
		func(p *LockDep) { p.Rev = "v1.2.0" },
		func(p *LockDep) { p.Publisher = "official" },
	} {
		bad := pin
		adjust(&bad)
		if err := validCatalogLockBinding("catalog:owner/data", bad); err == nil {
			t.Fatalf("accepted invalid lock pin: %+v", bad)
		}
	}
}

func TestFrozenCatalogUsesVerifiedCacheOffline(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(root, "cache")
	t.Setenv("AEVIX_CACHE_DIR", cache)
	source := filepath.Join(root, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"aevix.toml": "[package]\nname = \"data\"\nversion = \"1.2.0\"\n",
		"lib.aev":    "pub func data(): int { return 42; }\n",
	} {
		if err := os.WriteFile(filepath.Join(source, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	sum, err := checksumDir(source)
	if err != nil {
		t.Fatal(err)
	}
	pin := LockDep{
		Version: "1.2.0", Source: "catalog+github+owner/data",
		Rev: strings.Repeat("a", 40), ArchiveSHA: strings.Repeat("c", 64),
		Checksum: sum, Publisher: "verified",
	}
	entry, err := frozenCacheDir("data", pin)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveVerifiedFrozenCache(entry, source, pin.Checksum); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(root, "consumer")
	if _, err := stageFrozenPackage(stage, "data", pin, true); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(stage, "lib.aev")); err != nil || !strings.Contains(string(got), "return 42;") {
		t.Fatalf("offline source = %q (%v)", got, err)
	}
	bad := pin
	bad.ArchiveSHA = strings.Repeat("d", 64)
	if _, err := stageFrozenPackage(filepath.Join(root, "bad"), "data", bad, true); err == nil ||
		!strings.Contains(err.Error(), "verified offline cache miss") {
		t.Fatalf("offline cache reused across archive digests: %v", err)
	}
}
