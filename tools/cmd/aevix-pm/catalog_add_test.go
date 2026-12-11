package main

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogOptionsAndPublisherOptIn(t *testing.T) {
	fixture, _, _, _ := testCatalog(t)
	opt, err := parseCatalogAdd([]string{"Other/Text", "--as", "texts"})
	if err != nil || opt.Qualified != "other/text" || opt.Alias != "texts" || opt.AllowUnverified {
		t.Fatalf("options %+v (%v)", opt, err)
	}
	if _, err := selectCatalogAdd(&fixture, opt, "0.16.0"); err == nil ||
		!strings.Contains(err.Error(), "unverified") {
		t.Fatalf("unverified package accepted: %v", err)
	}
	opt.AllowUnverified = true
	if _, err := selectCatalogAdd(&fixture, opt, "0.16.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := selectCatalogAdd(&fixture, opt, "0.15.0"); err == nil {
		t.Fatal("minimum compiler requirement ignored")
	}
	for _, args := range [][]string{{"other/text", "--as", "std"}, {"other/text", "--version", "1.x"},
		{"other/text", "--git", "remote"}, {"other/text", "--allow-unverified", "--allow-unverified"}} {
		if _, err := parseCatalogAdd(args); err == nil {
			t.Fatalf("accepted invalid options: %v", args)
		}
	}
}

func TestCatalogAddPinsAliasAndReinstallsWithoutNetwork(t *testing.T) {
	dir := t.TempDir()
	root, project := filepath.Join(dir, "consumer"), filepath.Join(dir, "stats")
	t.Setenv("AEVIX_CACHE_DIR", filepath.Join(dir, "cache"))
	for _, name := range []string{root, project, filepath.Join(root, "helper")} {
		if err := os.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(folder, name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(root, "aevix.toml", "# Keep this comment.\n[package]\nname = \"app\"\nversion = \"1.0.0\"\n\n[dependencies]\nhelper = { path = \"helper\", version = \"1.0.0\" }\n")
	write(root, "main.aev", "import \"statistics:lib\" as stats;\nprint stats.answer();\n")
	write(filepath.Join(root, "helper"), "lib.aev", "func ignored(): int { return 7; }\n")
	write(project, "aevix.toml", "[package]\nname = \"stats\"\nversion = \"1.2.0\"\n")
	write(project, "LICENSE", "Fixture license.")
	write(project, "README.md", "Example package used to validate catalog locks.")
	write(project, "lib.aev", "pub func answer(): int { return 42; }\n")
	archive := filepath.Join(dir, "stats.tar.gz")
	sha, err := writeReproduciblePackage(project, archive)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	m, err := readFrozenManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	old, err := buildLock(root, m, func(string) bool { return false }, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeLock(root, old); err != nil {
		t.Fatal(err)
	}
	release := catalogRelease{Name: "owner/stats", Version: "1.2.0", Commit: strings.Repeat("a", 40),
		ArchiveSHA: sha, MinCompiler: "0.16.0", Publisher: "verified"}
	opt := catalogAddOptions{Qualified: release.Name, Alias: "statistics"}
	requests := 0
	client := &http.Client{Transport: catalogTestTransport(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.URL.String() != release.archiveURL() {
			t.Fatalf("wrong archive request: %s", req.URL.String())
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(content)), ContentLength: int64(len(content))}, nil
	})}
	var output bytes.Buffer
	if err := recordCatalogAdd(root, opt, release, client, &output); err != nil ||
		!strings.Contains(output.String(), "verified publisher") {
		t.Fatalf("add result %q (%v)", output.String(), err)
	}
	lock, err := readFrozenLock(root)
	if err != nil {
		t.Fatal(err)
	}
	pin := lock.Dependencies["statistics"]
	if pin.Source != "catalog+github+owner/stats" || pin.ArchiveSHA != sha ||
		pin.Rev != release.Commit || pin.Publisher != "verified" || lock.Dependencies["helper"] != old.Dependencies["helper"] {
		t.Fatalf("unexpected lock: %+v", lock.Dependencies)
	}
	if manifest, err := os.ReadFile(filepath.Join(root, manifestName)); err != nil ||
		!strings.Contains(string(manifest), "Keep this comment") || !strings.Contains(string(manifest), "catalog:owner/stats") {
		t.Fatalf("manifest lost context: %q (%v)", manifest, err)
	}
	if err := recordCatalogAdd(root, opt, release, client, &output); err == nil || requests != 1 {
		t.Fatal("existing dependency was overwritten or downloaded again")
	}
	target := filepath.Join(root, "lib", "statistics")
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	m, err = readFrozenManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateFrozenLock(root, m, lock); err != nil {
		t.Fatal(err)
	}
	if err := installFrozen(root, m, lock, true); err != nil || requests != 1 {
		t.Fatalf("offline reinstall failed: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(target, "lib.aev")); err != nil ||
		!strings.Contains(string(data), "answer") {
		t.Fatalf("offline install produced %q (%v)", data, err)
	}
	if compiler := os.Getenv("AEVIX_CATALOG_TEST_CLI"); compiler != "" {
		cmd := exec.Command(compiler, "run", "main.aev")
		cmd.Dir = root
		if result, err := cmd.CombinedOutput(); err != nil || string(result) != "42\n" {
			t.Fatalf("installed catalog import: %q (%v)", result, err)
		}
	}
	manifestPath, lockPath := filepath.Join(root, manifestName), filepath.Join(root, lockName)
	lockedBytes, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	opt.Alias = "alias_other"
	racing := &http.Client{Transport: catalogTestTransport(func(req *http.Request) (*http.Response, error) {
		f, err := os.OpenFile(manifestPath, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString("\n# User edit during download.\n"); err != nil || f.Close() != nil {
			t.Fatalf("concurrent edit failed: %v", err)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(content)), ContentLength: int64(len(content))}, nil
	})}
	if err := recordCatalogAdd(root, opt, release, racing, &output); err == nil ||
		!strings.Contains(err.Error(), "changed while adding") {
		t.Fatalf("concurrent edit not detected: %v", err)
	}
	if now, err := os.ReadFile(lockPath); err != nil || !bytes.Equal(lockedBytes, now) {
		t.Fatal("aborted add changed the existing lock")
	}
	if _, err := os.Stat(filepath.Join(root, "lib", "alias_other")); !os.IsNotExist(err) {
		t.Fatal("aborted add left a new installed package")
	}

}
