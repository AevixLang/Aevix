package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func cacheWriteFixture(t *testing.T, path, text string, perm os.FileMode) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), perm); err != nil {
		t.Fatal(err)
	}
	return path
}

func cacheKeyFixture(t *testing.T) objectCacheInputs {
	t.Helper()
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	libDir := path("toolchain")
	if err := os.Mkdir(libDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cacheWriteFixture(t, filepath.Join(libDir, "libexample"), "a library", 0o600)
	return objectCacheInputs{
		ProjectRoot:   dir,
		Source:        cacheWriteFixture(t, path("main.aev"), "print 1;", 0o600),
		AST:           cacheWriteFixture(t, path("ast.json"), "frontend bytes", 0o600),
		Manifest:      cacheWriteFixture(t, path("aevix.toml"), "[build]\n", 0o600),
		Tools:         []string{cacheWriteFixture(t, path("compiler"), "a compiler", 0o700)},
		ToolchainDirs: []string{libDir},
		Options:       []string{"release", "sos=false"},
	}
}

func mustObjectFingerprint(t *testing.T, inputs objectCacheInputs) [32]byte {
	t.Helper()
	key, err := fingerprintObjectInputs(inputs)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestObjectCacheFingerprintIncludesBytesAndEffectiveOptions(t *testing.T) {
	in := cacheKeyFixture(t)
	base := mustObjectFingerprint(t, in)
	differentASTName := in
	differentASTName.AST = cacheWriteFixture(t, filepath.Join(t.TempDir(), "fresh.json"), "frontend bytes", 0o600)
	if got := mustObjectFingerprint(t, differentASTName); got != base {
		t.Fatal("fresh scratch path alone invalidated cache")
	}
	cases := map[string]string{
		in.AST:      "rewrote import",
		in.Manifest: "[build] ",
		in.Tools[0]: "b compiler",
		filepath.Join(in.ToolchainDirs[0], "libexample"): "b library",
	}
	for path, changed := range cases {
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		stat, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(before) != len(changed) {
			t.Fatalf("same-size update required for %q", path)
		}
		cacheWriteFixture(t, path, changed, 0o600)
		if err := os.Chtimes(path, stat.ModTime(), stat.ModTime()); err != nil {
			t.Fatal(err)
		}
		if got := mustObjectFingerprint(t, in); got == base {
			t.Fatalf("bytes changed without invalidating %q", path)
		}
		cacheWriteFixture(t, path, string(before), 0o600)
	}
	changed := in
	changed.Options = []string{"debug", "sos=false"}
	if mustObjectFingerprint(t, changed) == base {
		t.Fatal("effective profile did not invalidate cache")
	}
	changed.Options = []string{"release", "sos=true"}
	if mustObjectFingerprint(t, changed) == base {
		t.Fatal("effective SOS option did not invalidate cache")
	}
	changed.Options = []string{"release", "native-symbol", "i64"}
	first := mustObjectFingerprint(t, changed)
	changed.Options = []string{"release", "native-symbol", "i32"}
	if mustObjectFingerprint(t, changed) == first {
		t.Fatal("native declaration options did not invalidate cache")
	}
}

// Positive cache tests must not inherit loader overrides from the caller
// (for example setup-python in GitHub Actions). Unset them; an empty value
// still represents a loader binding. Do not use this in parallel tests.
func clearTestCacheLoaderOverrides(t *testing.T) {
	t.Helper()
	for _, binding := range os.Environ() {
		name, _, _ := strings.Cut(binding, "=")
		if strings.HasPrefix(name, "LD_") || strings.HasPrefix(name, "DYLD_") || name == "GLIBC_TUNABLES" {
			// Setenv arranges cleanup and guards against use in a parallel test.
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestObjectCachePrivateDirectoryAndRedirectedToolchain(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("cache is currently enabled on macOS and Linux")
	}
	clearTestCacheLoaderOverrides(t)
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CACHE_HOME", root)
	cache, err := prepareObjectCache(cacheKeyFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(cache.dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("cache directory is not private: %v %v", info, err)
	}
	if err := os.Chmod(cache.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareObjectCache(cacheKeyFixture(t)); err == nil {
		t.Fatal("used publicly readable cache directory")
	}
	if err := os.Remove(cache.dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), cache.dir); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareObjectCache(cacheKeyFixture(t)); err == nil {
		t.Fatal("followed a cache directory symlink")
	}
	if err := os.Remove(cache.dir); err != nil {
		t.Fatal(err)
	}
	for _, override := range []struct{ name, value string }{
		{"LD_LIBRARY_PATH", root},
		{"DYLD_LIBRARY_PATH", ""},
		{"GLIBC_TUNABLES", ""},
	} {
		t.Run(override.name, func(t *testing.T) {
			t.Setenv(override.name, override.value)
			_, err := prepareObjectCache(cacheKeyFixture(t))
			if err == nil || !strings.Contains(err.Error(), "redirected compiler libraries") {
				t.Fatalf("loader override %s was not rejected by the loader guard: %v", override.name, err)
			}
		})
	}
}

func TestObjectCacheVerifiesPayloadAndAtomicallyPublishes(t *testing.T) {
	dir := t.TempDir()
	c := objectCache{dir: dir, key: [32]byte{9}}
	src := cacheWriteFixture(t, filepath.Join(t.TempDir(), "input.o"), "compiled data", 0o600)
	dst := cacheWriteFixture(t, filepath.Join(t.TempDir(), "output.o"), "previous", 0o600)
	if c.restore(dst) {
		t.Fatal("missing entry was treated as a hit")
	}
	if err := c.store(src); err != nil {
		t.Fatal(err)
	}
	exact := func(want string) {
		t.Helper()
		got, err := os.ReadFile(dst)
		if err != nil || string(got) != want {
			t.Fatalf("scratch object: got %q; want %q; %v", got, want, err)
		}
	}
	if !c.restore(dst) {
		t.Fatal("valid entry was not restored")
	}
	exact("compiled data")
	valid, err := os.ReadFile(c.entry())
	if err != nil {
		t.Fatal(err)
	}
	cacheWriteFixture(t, dst, "previous", 0o600)
	for _, offset := range []int{0, len(objectCacheEntryMagic), objectCacheHeaderSize - 1, len(valid) - 1} {
		corrupt := bytes.Clone(valid)
		corrupt[offset] ^= 0x7f
		if err := os.WriteFile(c.entry(), corrupt, 0o600); err != nil {
			t.Fatal(err)
		}
		if c.restore(dst) {
			t.Fatalf("corrupted byte %d was accepted", offset)
		}
		exact("previous")
	}
	if err := os.Remove(c.entry()); err != nil {
		t.Fatal(err)
	}
	link := cacheWriteFixture(t, filepath.Join(t.TempDir(), "valid"), string(valid), 0o600)
	if err := os.Symlink(link, c.entry()); err != nil {
		t.Fatal(err)
	}
	if c.restore(dst) {
		t.Fatal("accepted a symlink cache entry")
	}
	exact("previous")

	var writers sync.WaitGroup
	for i := 0; i < 10; i++ {
		writers.Add(1)
		go func() {
			defer writers.Done()
			if err := c.store(src); err != nil {
				t.Errorf("concurrent store: %v", err)
			}
		}()
	}
	writers.Wait()
	if !c.restore(dst) {
		t.Fatal("concurrent writers did not publish a complete entry")
	}
	exact("compiled data")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected staging files: %v %v", entries, err)
	}
}

func TestObjectCacheDoesNotStoreAgainstChangedInputs(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("cache is currently enabled on macOS and Linux")
	}
	clearTestCacheLoaderOverrides(t)
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CACHE_HOME", root)
	in := cacheKeyFixture(t)
	aux := cacheWriteFixture(t, filepath.Join(t.TempDir(), "libCompiler"), "old", 0o600)
	in.ToolchainFiles = []string{aux}
	cache, err := prepareObjectCache(in)
	if err != nil {
		t.Fatal(err)
	}
	cacheWriteFixture(t, aux, "new", 0o600)
	source := cacheWriteFixture(t, filepath.Join(t.TempDir(), "input.o"), "compiled data", 0o600)
	if err := cache.store(source); err == nil {
		t.Fatal("object built with changed linked input was published under an old key")
	}
	if _, err := os.Stat(cache.entry()); !os.IsNotExist(err) {
		t.Fatalf("changed-input entry was published: %v", err)
	}
}

func TestELFDependencyParserPreservesSpacedPaths(t *testing.T) {
	for _, test := range []struct {
		line, name, path string
		skip, bad        bool
	}{
		{"\tlibLLVM.so.23 => /tmp/установленный Aevix (test)/lib/libLLVM.so.23 (0x7ab8)", "libLLVM.so.23", "/tmp/установленный Aevix (test)/lib/libLLVM.so.23", false, false},
		{"\t/lib64/ld-linux-x86-64.so.2 (0xABC123)", "ld-linux-x86-64.so.2", "/lib64/ld-linux-x86-64.so.2", false, false},
		{"\tlinux-vdso.so.1 (0x1)", "", "", true, false},
		{"\tlibbad.so => not found", "", "", false, true},
		{"\tlibbad.so => relative/path (0x123)", "libbad.so", "relative/path", false, true},
		{"\tlibbad.so => /tmp/libbad.so (0xinvalid)", "", "", false, true},
	} {
		name, path, skip, err := parseELFDependencyLine(test.line)
		if name != test.name || path != test.path || skip != test.skip || (err != nil) != test.bad {
			t.Fatalf("%q = (%q, %q, %v, %v)", test.line, name, path, skip, err)
		}
	}
}
