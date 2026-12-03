package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDependencyCommandPreservesProjectManifest(t *testing.T) {
	root := makeProject(t)
	path := filepath.Join(root, manifestName)
	const header = "# project docs\r\n[package]\r\nname = \"app\" # comment\r\nversion = \"1.0.0\"\r\ndescription = \"keep me\"\r\n\r\n"
	const sections = "[build] # project entry\r\nentry = \"main.aev\"\r\n\r\n[test]\r\nfiles = [\"tests/smoke.aev\"]\r\n\r\n[user.settings]\r\nunknown = \"stay # literal\"\r\n"
	const deps = "[dependencies] # packages\r\n"
	original := header + deps + sections
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	dep := makeDepDir(t, t.TempDir(), "sample", "1.0.0")
	if err := cmdAdd([]string{"sample", "--path", dep}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); !strings.HasPrefix(got, header+deps+"sample = { ") || !strings.HasSuffix(got, sections) {
		t.Fatalf("unexpected changed headings or non-package sections: %q", got)
	}
	if err := cmdRemove([]string{"sample"}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil || string(data) != original {
		t.Fatalf("manifest did not round-trip: %q (%v)", data, err)
	}
}
