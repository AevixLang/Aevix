package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCreateProject(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"..", "../escape", "a/b", ".hidden", "bad name", "123"} {
		if _, err := createProject(dir, name); err == nil {
			t.Errorf("accepted name %q", name)
		}
	}
	root, err := createProject(dir, "sample_app")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := loadProject(filepath.Join(root, "src"))
	if err != nil || cfg.entry != "src/main.aev" || !reflect.DeepEqual(cfg.tests, []string{"tests/smoke.aev"}) {
		t.Fatalf("bad scaffold: %+v: %v", cfg, err)
	}
	path := filepath.Join(root, "src", "main.aev")
	if err := os.WriteFile(path, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := createProject(dir, "sample_app"); err == nil {
		t.Fatal("overwrote existing project")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatalf("existing file changed: %q, %v", data, err)
	}
}
