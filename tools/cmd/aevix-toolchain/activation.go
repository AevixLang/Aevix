package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func installStableUpdate(base string, out, stderr io.Writer) error {
	if os.Geteuid() == 0 {
		return errors.New("use the signed install launcher for system-wide updates")
	}
	current, err := defaultVersion(base)
	if err != nil || !stableReleaseVersion.MatchString(current) {
		return errors.New("updates require an installed stable default")
	}
	pinned, err := hex.DecodeString(pinnedReleaseKeyHex)
	if err != nil {
		return errors.New("invalid trust root in the launcher")
	}
	metadata := releaseHTTP(25 * time.Second)
	latest, err := discoverStableRelease(metadata)
	if err != nil {
		return err
	}
	release, err := loadReleaseAssets(metadata, pinned, latest, runtime.GOOS+"-"+runtime.GOARCH)
	if err != nil {
		return err
	}
	if !stableVersionLess(current, latest) {
		_, err := fmt.Fprintf(out, "No newer signed update: default %s, published %s.\n", current, latest)
		return err
	}
	dir := filepath.Join(base, "versions", latest)
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		installer, err := managedInstaller(base)
		if err != nil {
			return err
		}
		if err := preferredReleaseStage(metadata, releaseHTTP(12*time.Minute), base, installer, release, pinned, out, stderr); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	receipt, err := readSmallRegularFile(filepath.Join(dir, ".archive-sha256"), 65)
	if err != nil || strings.TrimSpace(string(receipt)) != release.SHA256 {
		return fmt.Errorf("installed Aevix %s does not match the signed release; default unchanged", latest)
	}
	return activateChecked(base, latest, current, out, stderr)
}

func activateChecked(base, version, expected string, out, stderr io.Writer) error {
	if os.Geteuid() == 0 {
		return errors.New("use the signed install launcher for system-wide activation")
	}
	installer, err := managedInstaller(base)
	if err != nil {
		return err
	}
	compiler, err := installedCompiler(base, version)
	if err != nil {
		return fmt.Errorf("select Aevix %s: %w", version, err)
	}
	if err := smokeToolchain(compiler, version); err != nil {
		return fmt.Errorf("Aevix %s did not pass its smoke test; default unchanged: %w", version, err)
	}
	prefix := filepath.Dir(filepath.Dir(base))
	cmd := exec.Command(installer, "switch", "--prefix", prefix,
		"--version", version, "--expect-current", expected)
	cmd.Stdout, cmd.Stderr = out, stderr
	return cmd.Run()
}

func smokeToolchain(compiler, version string) error {
	dir, err := os.MkdirTemp("", "aevix-update-smoke-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "main.aev"), []byte("print 42;\n"), 0600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "aevix.toml"), []byte("[package]\nname = \"aevix-update-probe\"\nversion = \"0.0.0\"\n"), 0600); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	run := func(exe string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "HOME=" + dir, "TMPDIR=" + dir,
			"XDG_CACHE_HOME=" + dir, "AEVIX_OBJECT_CACHE=0", "LC_ALL=C"}
		return cmd.CombinedOutput()
	}
	banner, err := run(compiler, "--version")
	if err != nil || string(banner) != "Aevix "+version+"\n" {
		return errors.New("installed compiler version did not match")
	}
	if log, err := run(compiler, "build", "-o", "./probe"); err != nil {
		return fmt.Errorf("could not compile the test program: %.300s (%w)", log, err)
	}
	if actual, err := run(filepath.Join(dir, "probe")); err != nil || string(actual) != "42\n" {
		return errors.New("compiled test program did not produce the expected result")
	}
	return nil
}
