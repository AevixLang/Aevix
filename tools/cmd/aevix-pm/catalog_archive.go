package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func catalogOrigin(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() {
		return false
	}
	switch u.Hostname() {
	case "github.com", "raw.githubusercontent.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com",
		"github-releases.githubusercontent.com":
		return true
	}
	return false
}

func verifiedCatalogHTTP() *http.Client {
	c := *registryHTTPClient
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !catalogOrigin(req.URL) {
			return errors.New("unapproved signed catalog download redirect")
		}
		return nil
	}
	return &c
}

// stageCatalogArchive leaves target absent on verification or extraction
// failure, and never modifies a previously materialized dependency.
func stageCatalogArchive(client *http.Client, release catalogRelease, target string) error {
	if !catalogIdentityPattern.MatchString(release.Name) ||
		!catalogVersionPattern.MatchString(release.Version) ||
		!catalogSHA256Pattern.MatchString(release.ArchiveSHA) || release.Revoked {
		return errors.New("invalid or revoked signed catalog archive identity")
	}
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return err
		}
		return fmt.Errorf("will not replace an existing package stage: %s", target)
	}
	scratch, err := os.MkdirTemp(filepath.Dir(target), ".aevix-catalog-install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	address := release.archiveURL()
	origin, err := url.Parse(address)
	if err != nil || !catalogOrigin(origin) {
		return errors.New("unapproved package archive URL")
	}
	resp, err := registryResponse(client, address, "catalog package archive", registryDownloadLimit)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	archive := filepath.Join(scratch, "archive")
	f, err := os.OpenFile(archive, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	sum := sha256.New()
	copyErr := copyRegistryBody(io.MultiWriter(f, sum), resp.Body, "catalog package archive", registryDownloadLimit)
	if err := errors.Join(copyErr, f.Close()); err != nil {
		return err
	}
	if fmt.Sprintf("%x", sum.Sum(nil)) != release.ArchiveSHA {
		return fmt.Errorf("archive checksum does not match the signed release %s@%s", release.Name, release.Version)
	}
	tree := filepath.Join(scratch, "package")
	if err := os.Mkdir(tree, 0700); err != nil {
		return err
	}
	if err := unpackTarball(archive, tree); err != nil {
		return err
	}
	if err := validateCatalogSourceTree(release, tree); err != nil {
		return err
	}
	return os.Rename(tree, target)
}

func validateCatalogSourceTree(release catalogRelease, tree string) error {
	if err := packagePublicationDocuments(tree); err != nil {
		return err
	}
	m, err := readFrozenManifest(tree)
	if err != nil {
		return err
	}
	_, leaf, _ := strings.Cut(release.Name, "/")
	if m.Name != leaf || m.Version != release.Version {
		return fmt.Errorf("source manifest does not match %s@%s", release.Name, release.Version)
	}
	hasSource := false
	err = filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == tree {
			return err
		}
		rel, err := filepath.Rel(tree, path)
		if err != nil {
			return err
		}
		top, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		if strings.HasPrefix(d.Name(), ".") || top == "lib" {
			return fmt.Errorf("unpublished path in source package: %s", rel)
		}
		if d.IsDir() {
			switch d.Name() {
			case "build", "dist", "target", "venv", "node_modules", "__pycache__":
				return fmt.Errorf("generated path in source package: %s", rel)
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("special file in source package: %s", rel)
		}
		if filepath.Ext(d.Name()) == ".aev" {
			hasSource = true
			return nil
		}
		if path == filepath.Join(tree, d.Name()) && (d.Name() == manifestName || publicPackageDocument(d.Name())) {
			return nil
		}
		return fmt.Errorf("non-source file in source package: %s", rel)
	})
	if err != nil {
		return err
	}
	if !hasSource {
		return errors.New("catalog package has no Aevix source")
	}
	return nil
}
