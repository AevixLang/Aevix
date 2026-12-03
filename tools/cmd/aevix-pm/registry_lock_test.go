package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnrelatedCommandsPreserveMixedDependencyPins(t *testing.T) {
	root := makeProject(t)
	t.Setenv("AEVIX_CACHE_DIR", t.TempDir())
	if err := cmdInit([]string{"app"}); err != nil {
		t.Fatal(err)
	}
	add := func(args ...string) {
		t.Helper()
		if err := cmdAdd(args); err != nil {
			t.Fatalf("add %v: %v", args, err)
		}
	}
	pin := func(name string) LockDep {
		t.Helper()
		l, err := readLock(root)
		if err != nil {
			t.Fatal(err)
		}
		d, ok := l.Dependencies[name]
		if !ok {
			t.Fatalf("lock has no %s", name)
		}
		return d
	}
	origins := t.TempDir()
	gitRoot := makeGitDep(t, origins, "gitdep", "1.0.0")
	add("gitdep", "--git", gitRoot)
	gitPin := pin("gitdep")
	if !strings.HasPrefix(gitPin.Source, "git+") || len(gitPin.Rev) != 40 {
		t.Fatalf("Git dep not pinned: %+v", gitPin)
	}

	registry := t.TempDir()
	const localPkg, localVersion = "dirdep", "2.1.0"
	localDir := makeDepDir(t, origins, localPkg, localVersion)
	if err := copyTree(localDir, filepath.Join(registry, localPkg, "versions", localVersion)); err != nil {
		t.Fatal(err)
	}
	if err := registryAddVersion(filepath.Join(registry, localPkg), localVersion); err != nil {
		t.Fatal(err)
	}
	add(localPkg, "--registry", registry)
	dirPin := pin(localPkg)
	if dirPin.Source != "registry+file+"+filepath.ToSlash(registry) || dirPin.Rev != localVersion || dirPin.Version != localVersion {
		t.Fatalf("unexpected directory registry pin: %+v", dirPin)
	}

	const webPkg, webVersion = "webdep", "5.2.0"
	webDir := makeDepDir(t, origins, webPkg, webVersion)
	archive := filepath.Join(t.TempDir(), "webdep.tar.gz")
	if err := packTarball(webDir, archive); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/packages/" + webPkg:
			_ = json.NewEncoder(w).Encode(map[string][]string{"versions": {webVersion}})
		case "/packages/" + webPkg + "/versions/" + webVersion:
			http.ServeFile(w, r, archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	add(webPkg, "--registry", server.URL)
	webPin := pin(webPkg)
	if webPin.Source != "registry+http+"+server.URL || webPin.Rev != webVersion || webPin.Version != webVersion {
		t.Fatalf("unexpected HTTP registry pin: %+v", webPin)
	}
	for name, dir := range map[string]string{localPkg: localDir, webPkg: webDir} {
		checksum, err := checksumDir(dir)
		if err != nil || pin(name).Checksum != checksum {
			t.Fatalf("%s: wrong checksum: %q, want %q (err: %v)", name, pin(name).Checksum, checksum, err)
		}
	}

	assertRegistryPins := func() {
		t.Helper()
		for name, want := range map[string]LockDep{localPkg: dirPin, webPkg: webPin} {
			if got := pin(name); got != want {
				t.Fatalf("%s pin changed from %+v to %+v", name, want, got)
			}
		}
	}
	assertBeforeGitUpdate := func() {
		t.Helper()
		assertRegistryPins()
		if got := pin("gitdep"); got != gitPin {
			t.Fatalf("Git pin changed from %+v to %+v", gitPin, got)
		}
	}
	assertBeforeGitUpdate()

	// A fresh tag is available, but unrelated commands must not re-pin Git.
	makeGitDep(t, origins, "gitdep", "1.1.0")
	add("pathdep", "--path", makeDepDir(t, origins, "pathdep", "3.0.0"))
	assertBeforeGitUpdate()
	if err := cmdUpdate([]string{"pathdep"}); err != nil {
		t.Fatal(err)
	}
	assertBeforeGitUpdate()
	if err := cmdRemove([]string{"pathdep"}); err != nil {
		t.Fatal(err)
	}
	assertBeforeGitUpdate()
	if err := cmdUpdate([]string{webPkg}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("expected explicit registry update error, got %v", err)
	}
	assertBeforeGitUpdate()

	if err := cmdUpdate(nil); err != nil {
		t.Fatal(err)
	}
	assertRegistryPins()
	if got := pin("gitdep"); got.Version != "1.1.0" || got.Rev == gitPin.Rev {
		t.Fatalf("Git pin did not advance after explicit update: %+v", got)
	}

	// The preserved mixed lock can restore every package from scratch.
	if err := os.RemoveAll(filepath.Join(root, "lib")); err != nil {
		t.Fatal(err)
	}
	if err := cmdInstall(nil); err != nil {
		t.Fatalf("install mixed lock: %v", err)
	}
	for _, name := range []string{"gitdep", localPkg, webPkg} {
		if !hasAevSource(filepath.Join(root, "lib", name)) {
			t.Fatalf("install did not restore %s", name)
		}
	}
}
