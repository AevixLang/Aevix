package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// stagePublishTree exports source and documented metadata only. The source
// package's lock and lib tree are not distributed: the consumer's verified
// root graph determines dependency versions.
func stagePublishTree(src, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	foundSource := false
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil || rel == "." {
			return err
		}
		base := d.Name()
		isRoot := filepath.Dir(rel) == "."
		if strings.HasPrefix(base, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() && d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to publish symlink: %s", rel)
		}
		if d.IsDir() {
			switch base {
			case "build", "dist", "target", "venv", "node_modules", "__pycache__":
				return filepath.SkipDir
			case "lib":
				if isRoot {
					return filepath.SkipDir
				}
			}
			return nil
		}
		isSource := filepath.Ext(base) == ".aev"
		isMetadata := isRoot && (base == manifestName || publicPackageDocument(base))
		if !isSource && !isMetadata {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("not a regular package file: %s", rel)
		}
		if err := copyPublishFile(path, filepath.Join(dst, rel)); err != nil {
			return err
		}
		foundSource = foundSource || isSource
		return nil
	})
	if err != nil {
		return err
	}
	if !foundSource {
		return fmt.Errorf("package contains no publishable .aev source")
	}
	return nil
}

func publicPackageDocument(base string) bool {
	upper := strings.ToUpper(base)
	switch upper {
	case "README", "README.MD", "README.TXT", "LICENSE", "LICENSE.MD", "LICENSE.TXT",
		"COPYING", "COPYING.TXT", "NOTICE", "NOTICE.MD", "NOTICE.TXT":
		return true
	}
	return false
}

func copyPublishFile(src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	next, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(next, f)
	closeErr := next.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

// publishToDirectory serializes updates for one package and never overwrites
// a previously published version. A failed index save rolls back this upload.
func publishToDirectory(registry, src, name, version string) (string, error) {
	if err := os.MkdirAll(registry, 0o755); err != nil {
		return "", err
	}
	pkg := filepath.Join(registry, name)
	versions := filepath.Join(pkg, "versions")
	for _, dir := range []string{pkg, versions} {
		if err := os.Mkdir(dir, 0o755); err != nil && !os.IsExist(err) {
			return "", err
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return "", fmt.Errorf("not a real registry directory: %s", dir)
		}
	}
	guard := filepath.Join(pkg, ".aevix-publish-lock")
	if err := os.Mkdir(guard, 0o700); err != nil {
		return "", fmt.Errorf("acquire publish lock %s: %w", guard, err)
	}
	defer os.Remove(guard)
	target := filepath.Join(versions, version)
	for _, existing := range []string{target, target + ".tar.gz"} {
		if _, err := os.Lstat(existing); err == nil {
			return "", fmt.Errorf("%s@%s is already published", name, version)
		} else if !os.IsNotExist(err) {
			return "", err
		}
	}
	stage, err := os.MkdirTemp(versions, ".aevix-release-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	next := filepath.Join(stage, "package")
	if err := copyTree(src, next); err != nil {
		return "", err
	}
	if err := os.Rename(next, target); err != nil {
		return "", err
	}
	if err := registryAddVersion(pkg, version); err != nil {
		if rollback := os.RemoveAll(target); rollback != nil {
			return "", fmt.Errorf("publish index: %w; remove unindexed version: %w", err, rollback)
		}
		return "", fmt.Errorf("publish index: %w", err)
	}
	return target, nil
}
