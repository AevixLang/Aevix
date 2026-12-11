package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
)

const firstSplitRelease = "0.16.0"

type plannedAsset struct {
	Asset  string `json:"asset"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

type componentPlan struct {
	Schema     int          `json:"schema"`
	Version    string       `json:"version"`
	Target     string       `json:"target"`
	FullSHA256 string       `json:"full_sha256"`
	Core       plannedAsset `json:"core"`
	LLVM       plannedAsset `json:"llvm"`
	NeedLLVM   bool         `json:"need_llvm"`
}

func preferredReleaseStage(meta, download *http.Client, base, installer string, release releaseAssets,
	key ed25519.PublicKey, out, stderr io.Writer) error {
	if stableVersionLess(release.Version, firstSplitRelease) {
		return runVerifiedStage(download, base, installer, release, key, out, stderr)
	}
	scratch, err := os.MkdirTemp("", "aevix-split-download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	address := releaseDownloadBase + "/v" + release.Version + "/"
	var metadata, signature bytes.Buffer
	if err := releaseGET(meta, address+"aevix-components-"+release.Target+".json", 16<<10, &metadata); err != nil {
		return fmt.Errorf("download signed component manifest: %w", err)
	}
	if err := releaseGET(meta, address+"components-"+release.Target+".ed25519", ed25519.SignatureSize, &signature); err != nil {
		return fmt.Errorf("download component signature: %w", err)
	}
	if signature.Len() != ed25519.SignatureSize {
		return errors.New("invalid component signature length")
	}
	manifestFile := filepath.Join(scratch, "component-manifest.json")
	if err := os.WriteFile(manifestFile, metadata.Bytes(), 0600); err != nil {
		return err
	}
	prefix := filepath.Dir(filepath.Dir(base))
	args := []string{"--prefix", prefix, "--version", release.Version, "--components", manifestFile,
		"--public-key", hex.EncodeToString(key), "--component-signature", hex.EncodeToString(signature.Bytes())}
	planCmd := exec.Command(installer, append([]string{"component-plan"}, args...)...)
	planCmd.Stderr = stderr
	raw, err := planCmd.Output()
	if err != nil {
		return fmt.Errorf("verify specific release components: %w", err)
	}
	var plan componentPlan
	if err := json.Unmarshal(raw, &plan); err != nil {
		return err
	}
	if err := checkComponentPlan(plan, release); err != nil {
		return err
	}
	core := filepath.Join(scratch, "core.tar.gz")
	if err := downloadComponentAsset(download, address, core, plan.Core); err != nil {
		return err
	}
	args = append(args, "--core", core)
	if plan.NeedLLVM {
		llvm := filepath.Join(scratch, "llvm.tar.gz")
		if err := downloadComponentAsset(download, address, llvm, plan.LLVM); err != nil {
			return err
		}
		args = append(args, "--llvm", llvm)
	}
	command := exec.Command(installer, append([]string{"stage-components"}, args...)...)
	command.Stdout, command.Stderr = out, stderr
	return command.Run()
}

func checkComponentPlan(plan componentPlan, release releaseAssets) error {
	if plan.Schema != 1 || plan.Version != release.Version || plan.Target != release.Target || plan.FullSHA256 != release.SHA256 ||
		plan.Core.Asset != fmt.Sprintf("aevix-%s-%s-core.tar.gz", release.Version, release.Target) ||
		plan.LLVM.Asset != fmt.Sprintf("aevix-llvm-%s-%s.tar.gz", release.Target, plan.LLVM.SHA256) {
		return errors.New("split package does not match the previously verified full release identity")
	}
	for _, asset := range []plannedAsset{plan.Core, plan.LLVM} {
		if !releaseHashPattern.MatchString(asset.SHA256) || asset.Bytes <= 0 || asset.Bytes > maxDownloadedArchive {
			return fmt.Errorf("invalid signed component size or SHA-256 for %s", asset.Asset)
		}
	}
	return nil
}

func downloadComponentAsset(client *http.Client, address, local string, asset plannedAsset) error {
	out, err := os.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	h := sha256.New()
	fetchErr := releaseGET(client, address+asset.Asset, asset.Bytes, io.MultiWriter(out, h))
	stat, statErr := out.Stat()
	if err := errors.Join(fetchErr, statErr, out.Close()); err != nil {
		return err
	}
	if stat.Size() != asset.Bytes || hex.EncodeToString(h.Sum(nil)) != asset.SHA256 {
		return fmt.Errorf("downloaded %s does not match signed component size and checksum", asset.Asset)
	}
	return nil
}
