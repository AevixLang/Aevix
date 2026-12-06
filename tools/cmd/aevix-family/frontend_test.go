package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func testComponent(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func TestFrontendLayouts(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name := "aevix-frontend"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	workspace := filepath.Join(root, "source")
	source := filepath.Join(workspace, "backend", "build", name)
	testComponent(t, source, "", 0755)
	if got, err := frontendFor(filepath.Join(workspace, "aevix")); err != nil || got != source {
		t.Fatalf("checkout frontend = %q, %v", got, err)
	}

	installed := filepath.Join(root, "installed version")
	cli := filepath.Join(installed, "bin", "aevix")
	marker := filepath.Join(installed, "share", "aevix", "install.json")
	bundled := filepath.Join(installed, "libexec", "aevix", name)
	fallback := filepath.Join(installed, "bin", "backend", "build", name)
	testComponent(t, fallback, "", 0755)
	testComponent(t, marker, "{", 0644)
	if _, err := frontendFor(cli); err == nil {
		t.Fatal("invalid installed manifest fell back to the checkout frontend")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	testComponent(t, marker, fmt.Sprintf(`{"schema":1,"version":"test","target":%q}`, runtime.GOOS+"-"+runtime.GOARCH), 0644)
	if _, err := frontendFor(cli); err == nil {
		t.Fatal("missing installed frontend fell back to the checkout frontend")
	}
	testComponent(t, bundled, "", 0755)
	if got, err := frontendFor(cli); err != nil || got != bundled {
		t.Fatalf("installed frontend = %q, %v", got, err)
	}

	if runtime.GOOS != "windows" {
		if err := os.Remove(bundled); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(source, bundled); err != nil {
			t.Fatal(err)
		}
		if _, err := frontendFor(cli); err == nil {
			t.Fatal("accepted redirected bundle component")
		}
	}
}
