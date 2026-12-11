package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLocalToolchainSelection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX toolchains")
	}
	dir := t.TempDir()
	base := filepath.Join(dir, "install root", "lib", "aevix")
	project := filepath.Join(dir, "project")
	child := filepath.Join(project, "src", "nested")
	clean := filepath.Join(dir, "another project")
	write := func(path, data string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	install := func(version, target string) {
		root := filepath.Join(base, "versions", version)
		write(filepath.Join(root, "share", "aevix", "install.json"), fmt.Sprintf(`{"schema":1,"version":%q,"target":%q}`, version, target), 0600)
		write(filepath.Join(root, "bin", "aevix"), fmt.Sprintf("#!/bin/sh\nprintf '%%s:%%s:%%s\\n' '%s' \"$1\" \"$2\"\nexit 23\n", version), 0700)
	}
	platform := runtime.GOOS + "-" + runtime.GOARCH
	install("0.14.0", platform)
	install("0.15.0", platform)
	install("0.16.0", "wrong-platform")
	current := filepath.Join(base, "current")
	if err := os.Symlink(filepath.Join("versions", "0.15.0"), current); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{child, clean} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(project, ".aevix-version"), "0.14.0\n", 0600)
	check := func(wd, override, want, source string) {
		t.Helper()
		got, err := selectToolchain(base, wd, override)
		if err != nil || got.Version != want || got.Source != source {
			t.Fatalf("got %#v (%v), want %s via %s", got, err, want, source)
		}
	}
	check(clean, "", "0.15.0", "default")
	check(child, "", "0.14.0", filepath.Join(project, ".aevix-version"))
	check(child, "0.15.0", "0.15.0", "command line")
	var out bytes.Buffer
	if err := runCLI(base, clean, []string{"list"}, nil, &out, &out); err != nil || out.String() != "0.14.0\n0.15.0 (default)\n" {
		t.Fatalf("list %q (%v)", out.String(), err)
	}
	out.Reset()
	err := runCLI(base, child, []string{"run", "+0.15.0", "arg with spaces", "--flag"}, nil, &out, &out)
	var status *exec.ExitError
	if !errors.As(err, &status) || status.ExitCode() != 23 || out.String() != "0.15.0:arg with spaces:--flag\n" {
		t.Fatalf("run %q (%v)", out.String(), err)
	}
	for _, scenario := range []struct {
		args []string
		want string
	}{
		{[]string{"build", "app.aev"}, "0.14.0:build:app.aev\n"},
		{[]string{"+0.15.0", "build", "with spaces.aev"}, "0.15.0:build:with spaces.aev\n"},
	} {
		out.Reset()
		err := runLauncher(base, child, scenario.args, nil, &out, &out)
		if !errors.As(err, &status) || status.ExitCode() != 23 || out.String() != scenario.want {
			t.Fatalf("launcher %v: %q (%v)", scenario.args, out.String(), err)
		}
	}
	out.Reset()
	if err := runLauncher(base, child, []string{"toolchain", "list"}, nil, &out, &out); err != nil ||
		out.String() != "0.14.0\n0.15.0 (default)\n" {
		t.Fatalf("launcher list %q (%v)", out.String(), err)
	}
	pin := filepath.Join(child, ".aevix-version")
	write(pin, "0.16.0\n", 0600)
	if _, err := selectToolchain(base, child, ""); err == nil || !strings.Contains(err.Error(), "0.16.0 selected by") {
		t.Fatalf("invalid platform fell back: %v", err)
	}
	write(pin, "0.13.0\n", 0600)
	if _, err := selectToolchain(base, child, ""); err == nil || !strings.Contains(err.Error(), "0.13.0 selected by") {
		t.Fatalf("missing pin fell back: %v", err)
	}
	write(pin, "../../escape\n", 0600)
	if _, err := selectToolchain(base, child, ""); err == nil {
		t.Fatal("invalid pin fell back")
	}
	check(child, "0.15.0", "0.15.0", "command line")
	if err := os.Remove(pin); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(project, ".aevix-version"), pin); err != nil {
		t.Fatal(err)
	}
	if _, err := selectToolchain(base, child, ""); err == nil {
		t.Fatal("symlink pin read")
	}
	if err := os.Remove(current); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../versions/0.15.0", current); err != nil {
		t.Fatal(err)
	}
	if _, err := selectToolchain(base, clean, ""); err == nil {
		t.Fatal("invalid default link accepted")
	}
}

func TestPinTargetsNearestProjectAndRequiresExplicitReplacement(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "lib", "aevix")
	top := filepath.Join(dir, "project")
	nested := filepath.Join(top, "examples", "one")
	child := filepath.Join(nested, "src")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{top, nested} {
		if err := os.WriteFile(filepath.Join(project, "aevix.toml"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, version := range []string{"0.15.0", "0.16.0"} {
		bundle := filepath.Join(base, "versions", version)
		for _, sub := range []string{"bin", "share/aevix"} {
			if err := os.MkdirAll(filepath.Join(bundle, sub), 0700); err != nil {
				t.Fatal(err)
			}
		}
		meta := fmt.Sprintf(`{"schema":1,"version":%q,"target":%q}`, version, runtime.GOOS+"-"+runtime.GOARCH)
		if err := os.WriteFile(filepath.Join(bundle, "share/aevix/install.json"), []byte(meta), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bundle, "bin/aevix"), []byte("fixture"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	run := func(wd string, args ...string) error {
		return runCLI(base, wd, append([]string{"pin"}, args...), nil, &out, &out)
	}
	if err := run(child, "0.15.0"); err != nil {
		t.Fatal(err)
	}
	if err := run(child, "0.15.0"); err != nil {
		t.Fatalf("same pin must be idempotent: %v", err)
	}
	if err := run(child, "0.16.0"); err == nil || !strings.Contains(err.Error(), "--replace") {
		t.Fatalf("implicit replacement was not rejected: %v", err)
	}
	if err := run(child, "--replace", "0.16.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(top, ".aevix-version")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected parent pin: %v", err)
	}
	pin := filepath.Join(nested, ".aevix-version")
	if got, err := os.ReadFile(pin); err != nil || string(got) != "0.16.0\n" {
		t.Fatalf("pin = %q (%v)", got, err)
	}
	if err := run(child, "--replace", "99.99.99"); err == nil {
		t.Fatal("pin accepted unavailable version")
	}
	if got, err := selectToolchain(base, child, ""); err != nil || got.Version != "0.16.0" {
		t.Fatalf("previous pin not usable: %+v (%v)", got, err)
	}
	if err := run(dir, "0.16.0"); err == nil || !strings.Contains(err.Error(), "no aevix.toml") {
		t.Fatalf("outside-project pin: %v", err)
	}
	if err := os.Remove(pin); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(top, "aevix.toml"), pin); err != nil {
		t.Fatal(err)
	}
	if err := run(child, "--replace", "0.16.0"); err == nil {
		t.Fatal("symlink pin overwritten")
	}
}
