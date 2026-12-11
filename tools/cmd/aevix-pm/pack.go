package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const packUsage = "usage: aevix pkg pack [--out FILE]"

func cmdPack(args []string) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println(packUsage)
		return nil
	}
	out := "aevix-package.tar.gz"
	if len(args) != 0 {
		if len(args) != 2 || args[0] != "--out" || args[1] == "" {
			return errors.New(packUsage)
		}
		out = args[1]
	}
	project, err := findProjectRoot()
	if err != nil {
		return err
	}
	return packReleaseProject(project, out, os.Stdout)
}

func packReleaseProject(root, output string, progress io.Writer) error {
	m, err := readFrozenManifest(root)
	if err != nil {
		return err
	}
	if !catalogIdentityPattern.MatchString("publisher/"+m.Name) || m.Name == "std" || !catalogVersionPattern.MatchString(m.Version) {
		return errors.New("publication requires a package name and an exact stable version")
	}
	if err := packagePublicationDocuments(root); err != nil {
		return err
	}
	output, err = filepath.Abs(output)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(output); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return err
		}
		return fmt.Errorf("will not overwrite %s", output)
	}
	scratch, err := os.MkdirTemp(filepath.Dir(output), ".aevix-pack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	stage := filepath.Join(scratch, "source")
	if err := stagePublishTree(root, stage); err != nil {
		return err
	}
	archive := filepath.Join(scratch, "archive")
	sum, err := writeReproduciblePackage(stage, archive)
	if err != nil {
		return err
	}
	if err := os.Link(archive, output); err != nil {
		return err
	}
	_, err = fmt.Fprintf(progress, "%s@%s\n%s  %s\n", m.Name, m.Version, sum, output)
	return err
}

func packagePublicationDocuments(root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	readme, license := false, false
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		name := strings.ToUpper(entry.Name())
		if !publicPackageDocument(name) {
			continue
		}
		readme = readme || strings.HasPrefix(name, "README")
		license = license || strings.HasPrefix(name, "LICENSE") || strings.HasPrefix(name, "COPYING")
	}
	if !readme || !license {
		return errors.New("public packages must include a README and a license")
	}
	return nil
}

func writeReproduciblePackage(stage, archive string) (string, error) {
	out, err := os.OpenFile(archive, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	compressed := gzip.NewWriter(io.MultiWriter(out, sum))
	tarball := tar.NewWriter(compressed)
	var total int64
	entries := 0
	walkErr := filepath.WalkDir(stage, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == stage {
			return err
		}
		rel, err := filepath.Rel(stage, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		entries++
		if entries > registryEntryLimit || strings.ContainsAny(rel, "\\\x00") {
			return errors.New("source package has too many files or an invalid name")
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		h := tar.Header{Name: rel, ModTime: time.Unix(0, 0).UTC(), Format: tar.FormatPAX}
		if info.IsDir() {
			h.Typeflag, h.Mode = tar.TypeDir, 0755
			h.Name += "/"
			return tarball.WriteHeader(&h)
		}
		if !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > registryExpandedLimit-total {
			return errors.New("source package is too large or contains special files")
		}
		total += info.Size()
		h.Typeflag, h.Mode, h.Size = tar.TypeReg, 0644, info.Size()
		if err := tarball.WriteHeader(&h); err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		_, readErr := io.CopyN(tarball, in, h.Size)
		return errors.Join(readErr, in.Close())
	})
	if err := errors.Join(walkErr, tarball.Close(), compressed.Close(), out.Close()); err != nil {
		return "", err
	}
	if st, err := os.Stat(archive); err != nil || st.Size() > registryDownloadLimit {
		return "", errors.New("source package archive exceeds the download limit")
	}
	return fmt.Sprintf("%x", sum.Sum(nil)), nil
}
