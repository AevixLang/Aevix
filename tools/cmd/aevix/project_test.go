package main

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestProjectManifest(t *testing.T) {
	data := `[package]
name = "demo"
[dependencies]
local = { path = "lib", version = "1.0" }
[build] # config
entry = "src/main#1.aev"
[test]
files = [
  "tests/second.aev", # declaration order
  "tests/first.aev",
]
`
	cfg, err := parseProjectManifest([]byte(data))
	if err != nil || cfg.entry != "src/main#1.aev" || !reflect.DeepEqual(cfg.tests, []string{"tests/second.aev", "tests/first.aev"}) {
		t.Fatalf("unexpected manifest: %+v, %v", cfg, err)
	}
	legacy, err := parseProjectManifest([]byte("[package]\nname = \"legacy\""))
	if err != nil || legacy.entry != "main.aev" {
		t.Fatalf("unexpected legacy config: %+v, %v", legacy, err)
	}
	for _, malformed := range []string{
		"[build]\nentry = 1", "[test]\nfiles = 1",
		"[build]\nentry = \"a.aev\"\nentry = \"b.aev\"",
		"[test]\nfiles = [\"a.aev\"\n[build]\nentry = \"a.aev\"",
		"[build]\nother = \"a.aev\"", "[build]\n[build]",
	} {
		if _, err := parseProjectManifest([]byte(malformed)); err == nil {
			t.Errorf("accepted invalid manifest: %q", malformed)
		}
	}
}

func TestProjectDiscoveryAndSourceConfinement(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(base, "project")
	nested := filepath.Join(p, "src", "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, contents := range map[string]string{
		filepath.Join(p, "aevix.toml"):      "[build]\nentry = \"src/main.aev\"",
		filepath.Join(p, "src", "main.aev"): "print 1;",
		filepath.Join(base, "outside.aev"):  "print 0;",
	} {
		if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := loadProject(nested)
	if err != nil || cfg.root != p {
		t.Fatalf("wrong root: %+v, %v", cfg, err)
	}
	if src, err := cfg.resolveSource(cfg.entry); err != nil || src != filepath.Join(p, "src", "main.aev") {
		t.Fatalf("wrong entry: %q, %v", src, err)
	}
	if err := os.Symlink(filepath.Join(base, "outside.aev"), filepath.Join(p, "escape.aev")); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	for _, path := range []string{"../outside.aev", filepath.Join(base, "outside.aev"), "escape.aev", "src/missing.aev", "aevix.toml"} {
		if _, err := cfg.resolveSource(path); err == nil {
			t.Errorf("accepted invalid source %q", path)
		}
	}
}

func TestProjectRunDelimiter(t *testing.T) {
	want := []string{"-v", "--sos", "-root", "value"}
	for _, args := range [][]string{
		append([]string{"--"}, want...),
		append([]string{"main.aev", "--"}, want...),
	} {
		opts := parseRunFlags(args)
		if opts.verbose || opts.sos || !reflect.DeepEqual(opts.args, want) {
			t.Fatalf("application args were consumed as tool flags: %+v", opts)
		}
	}
	opts, err := parseBuildFlags([]string{"-o", "bin/demo"})
	if err != nil || opts.output != "bin/demo" || opts.source != "" {
		t.Fatalf("bad project output option: %+v, %v", opts, err)
	}
}

func TestPublishExecutable(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "build"), filepath.Join(dir, "binary")
	if err := os.WriteFile(in, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := publishExecutable(filepath.Join(dir, "missing"), out); err == nil {
		t.Fatal("accepted missing input")
	}
	if content, err := os.ReadFile(out); err != nil || string(content) != "old" {
		t.Fatalf("failed promotion altered output: %q, %v", content, err)
	}
	if err := publishExecutable(in, out); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil || string(data) != "new" {
		t.Fatalf("wrong output: %q, %v", data, err)
	}
	if info, err := os.Stat(out); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0) {
		t.Fatalf("not executable: %v, %v", info, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasPrefix(f.Name(), ".aevix-output-") {
			t.Fatalf("orphaned temporary output %s", f.Name())
		}
	}
}

func TestBuildMode(t *testing.T) {
	opts, err := parseBuildFlags([]string{"--mode", "debug"})
	if err != nil || !opts.profile.debug {
		t.Fatalf("debug mode: %+v: %v", opts, err)
	}
	got := opts.profile.optimizeArgs([]string{"-passes=default<O2>", "-S"})
	if !reflect.DeepEqual(got, []string{"-passes=default<O0>", "-S"}) {
		t.Fatalf("debug optimized with %v", got)
	}
	for _, args := range [][]string{
		{"--mode", "none"}, {"--mode", "debug", "--sos"},
		{"--mode", "debug", "--profile", "data"},
		{"--mode", "release", "--mode", "debug"},
	} {
		if _, err := parseBuildFlags(args); err == nil {
			t.Errorf("accepted invalid flags %v", args)
		}
	}
}

func TestDefaultProjectExecutable(t *testing.T) {
	dir := t.TempDir()
	p := projectConfig{root: dir}
	for _, mode := range []string{"", "debug", "release"} {
		path, err := p.defaultExecutable(mode)
		if err != nil || filepath.Dir(filepath.Dir(path)) != filepath.Join(dir, ".aevix") {
			t.Fatalf("invalid path for mode %q: %q, %v", mode, path, err)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	p.root = t.TempDir()
	if err := os.Symlink(dir, filepath.Join(p.root, ".aevix")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.defaultExecutable("debug"); err == nil {
		t.Fatal("followed a build directory symlink")
	}
}
