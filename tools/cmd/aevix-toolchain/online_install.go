package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

func installFromRelease(base, version string, out, stderr io.Writer) error {
	if os.Geteuid() == 0 {
		return errors.New("do not run online toolchain installation as root; use the signed install launcher for system-wide installation")
	}
	if _, err := installedCompiler(base, version); err == nil {
		_, err := fmt.Fprintf(out, "Aevix %s is already installed; default unchanged.\n", version)
		return err
	}
	installer, err := managedInstaller(base)
	if err != nil {
		return err
	}
	pinned, err := hex.DecodeString(pinnedReleaseKeyHex)
	if err != nil {
		return errors.New("invalid embedded release key")
	}
	target := runtime.GOOS + "-" + runtime.GOARCH
	metadata := releaseHTTP(25 * time.Second)
	release, err := loadReleaseAssets(metadata, pinned, version, target)
	if err != nil {
		return fmt.Errorf("verify Aevix %s: %w", version, err)
	}
	return preferredReleaseStage(metadata, releaseHTTP(12*time.Minute), base, installer, release, pinned, out, stderr)
}

func managedInstaller(base string) (string, error) {
	exe := filepath.Join(base, "installer")
	st, err := os.Lstat(exe)
	prefix := filepath.Dir(filepath.Dir(base))
	if !filepath.IsAbs(base) || filepath.Base(base) != "aevix" || filepath.Base(filepath.Dir(base)) != "lib" ||
		prefix == string(filepath.Separator) {
		return "", errors.New("invalid managed installation prefix")
	}
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 || st.Mode().Perm()&0o022 != 0 {
		return "", errors.New("the managed installer is unavailable; reinstall with the signed full bundle first")
	}
	return exe, nil
}

func runVerifiedStage(client *http.Client, base, installer string, release releaseAssets, key ed25519.PublicKey, out, stderr io.Writer) error {
	scratch, err := os.MkdirTemp("", "aevix-download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	archive, err := stageReleaseDownload(client, release, scratch)
	if err != nil {
		return fmt.Errorf("download Aevix %s: %w", release.Version, err)
	}
	prefix := filepath.Dir(filepath.Dir(base))
	args := []string{"stage", "--prefix", prefix,
		"--version", release.Version, "--archive", archive, "--sha256", release.SHA256,
		"--public-key", hex.EncodeToString(key), "--signature", release.Signature}
	cmd := exec.Command(installer, args...)
	cmd.Stdout, cmd.Stderr = out, stderr
	return cmd.Run()
}
