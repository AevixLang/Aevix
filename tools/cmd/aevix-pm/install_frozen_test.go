package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestOfflineUsesOnlyVerifiedCacheAndFailedTransactionKeepsAllPackages(t *testing.T) {
	root := makeProject(t)
	cache := t.TempDir()
	t.Setenv("AEVIX_CACHE_DIR", cache)
	if err := cmdInit([]string{"app"}); err != nil {
		t.Fatal(err)
	}
	archives := map[string]string{}
	for _, name := range []string{"alpha", "beta"} {
		src := makeDepDir(t, t.TempDir(), name, "1.0.0")
		archives[name] = filepath.Join(t.TempDir(), "package.tgz")
		if err := packTarball(src, archives[name]); err != nil {
			t.Fatal(err)
		}
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if len(parts) == 2 {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"versions":["1.0.0"]}`))
			return
		}
		http.ServeFile(w, r, archives[parts[1]])
	}))
	defer server.Close()
	for _, name := range []string{"alpha", "beta"} {
		if err := cmdAdd([]string{name, "--registry", server.URL}); err != nil {
			t.Fatal(err)
		}
	}
	before := requests.Load()
	for _, name := range []string{"alpha", "beta"} {
		putText(t, filepath.Join(root, "lib", name, "lib.aev"), "old "+name)
	}
	if err := cmdInstall([]string{"--offline"}); err == nil || !strings.Contains(err.Error(), "offline cache miss") {
		t.Fatalf("expected offline miss, got %v", err)
	}
	if requests.Load() != before {
		t.Fatal("offline install contacted registry")
	}
	if err := cmdInstall([]string{"--locked"}); err != nil {
		t.Fatal(err)
	}

	lock, err := readLock(root)
	if err != nil {
		t.Fatal(err)
	}
	betaCache, err := frozenCacheDir("beta", lock.Dependencies["beta"])
	if err != nil {
		t.Fatal(err)
	}
	putText(t, filepath.Join(betaCache, "lib.aev"), "corrupted cached beta")
	for _, name := range []string{"alpha", "beta"} {
		putText(t, filepath.Join(root, "lib", name, "lib.aev"), "retained "+name)
	}
	before = requests.Load()
	if err := cmdInstall([]string{"--locked", "--offline"}); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected corrupted cache failure, got %v", err)
	}
	if requests.Load() != before {
		t.Fatal("offline install contacted registry")
	}
	for _, name := range []string{"alpha", "beta"} {
		if got := string(getBytes(t, filepath.Join(root, "lib", name, "lib.aev"))); got != "retained "+name {
			t.Fatalf("%s changed on batch failure: %q", name, got)
		}
	}
	if err := cmdInstall([]string{"--locked"}); err != nil {
		t.Fatalf("online cache repair: %v", err)
	}
	server.Close()
	if err := os.RemoveAll(filepath.Join(root, "lib")); err != nil {
		t.Fatal(err)
	}
	before = requests.Load()
	if err := cmdInstall([]string{"--locked", "--offline"}); err != nil {
		t.Fatalf("verified offline restore: %v", err)
	}
	if requests.Load() != before {
		t.Fatal("offline install contacted registry")
	}
	for _, name := range []string{"alpha", "beta"} {
		if got := string(getBytes(t, filepath.Join(root, "lib", name, "lib.aev"))); !strings.HasPrefix(got, "func f") {
			t.Fatalf("%s was not restored: %q", name, got)
		}
	}
}

func TestGitLockedOfflineVerifiesContentAndFullCommit(t *testing.T) {
	root := makeProject(t)
	t.Setenv("AEVIX_CACHE_DIR", t.TempDir())
	if err := cmdInit([]string{"app"}); err != nil {
		t.Fatal(err)
	}
	repo := makeGitDep(t, t.TempDir(), "gitdep", "1.0.0")
	if err := cmdAdd([]string{"gitdep", "--git", "file://" + filepath.ToSlash(repo), "--rev", "v1.0.0"}); err != nil {
		t.Fatal(err)
	}
	l, err := readLock(root)
	if err != nil {
		t.Fatal(err)
	}
	original := l.Dependencies["gitdep"]
	if !gitCommitPattern.MatchString(original.Rev) || original.RequestedRev != "v1.0.0" || !gitTreeChecksumValid(original.Checksum) {
		t.Fatalf("expected a verified commit with revision provenance, got %+v", original)
	}
	want := getBytes(t, filepath.Join(root, "lib", "gitdep", "lib.aev"))
	if err := os.RemoveAll(filepath.Join(root, "lib")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}
	if err := cmdInstall([]string{"--locked", "--offline"}); err != nil {
		t.Fatal(err)
	}
	if got := getBytes(t, filepath.Join(root, "lib", "gitdep", "lib.aev")); !reflect.DeepEqual(got, want) {
		t.Fatalf("offline content: %q; want %q", got, want)
	}
}
