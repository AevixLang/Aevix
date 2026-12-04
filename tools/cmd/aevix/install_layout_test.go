package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testLayout(t *testing.T, root string, marker installLayout) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(layoutPath(root)), 0755); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(marker)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layoutPath(root), b, 0644); err != nil {
		t.Fatal(err)
	}
}

func TestExecutableRootDistinguishesCheckoutAndInstalledSymlink(t *testing.T) {
	d := t.TempDir()
	legacy := filepath.Join(d, "checkout", "aevix")
	if got := executableRoot(legacy); got != filepath.Dir(legacy) {
		t.Fatalf("checkout root = %q", got)
	}
	prefix := filepath.Join(d, "тест prefix")
	testLayout(t, prefix, installLayout{1, releaseVersion, runtime.GOOS + "-" + runtime.GOARCH})
	bin := filepath.Join(prefix, "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(bin, "aevix")
	if err := os.WriteFile(exe, []byte("fake"), 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(d, "aevix")
	if err := os.Symlink(exe, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	physical, err := filepath.EvalSymlinks(prefix)
	if err != nil {
		t.Fatal(err)
	}
	if got := executableRoot(link); got != physical {
		t.Fatalf("root = %q, want %q", got, physical)
	}
	if got := componentPath(prefix, "runtime.o"); got != filepath.Join(prefix, "libexec", "aevix", "runtime.o") {
		t.Fatalf("runtime path = %q", got)
	}
}

func TestInstalledLLVMMissingDoesNotFallBackToPATH(t *testing.T) {
	old := rootDir
	t.Cleanup(func() { rootDir = old })
	rootDir = t.TempDir()
	testLayout(t, rootDir, installLayout{1, releaseVersion, runtime.GOOS + "-" + runtime.GOARCH})
	path := t.TempDir()
	if err := os.WriteFile(filepath.Join(path, "opt"), []byte("fake"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", path)
	if p, err := findLLVMTool("opt"); err == nil || !strings.Contains(err.Error(), "bundled LLVM tool opt") {
		t.Fatalf("wanted a missing bundled tool error, got path=%q err=%v", p, err)
	}
	testLayout(t, rootDir, installLayout{1, "incorrect", runtime.GOOS + "-" + runtime.GOARCH})
	if _, err := readInstallLayout(rootDir); err == nil {
		t.Fatal("accepted mismatched version")
	}
}
