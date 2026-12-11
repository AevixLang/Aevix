package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// Catalog aliases used by Aevix imports are local to the consuming project.
// Keep the signed owner/name in the manifest and lock, separate from the alias.
const catalogManifestPrefix = "catalog:"
const catalogLockPrefix = "catalog+github+"

func catalogManifestName(registry string) (string, bool) {
	name, ok := strings.CutPrefix(registry, catalogManifestPrefix)
	return name, ok && catalogIdentityPattern.MatchString(name)
}

func verifyCatalogPinIdentity(ownerAndName, version, commit, archiveSHA, publisher string) error {
	if !catalogIdentityPattern.MatchString(ownerAndName) ||
		!catalogVersionPattern.MatchString(version) ||
		!catalogCommitPattern.MatchString(commit) ||
		!catalogSHA256Pattern.MatchString(archiveSHA) {
		return fmt.Errorf("invalid identity, commit or archive digest for catalog package %q", ownerAndName)
	}
	switch publisher {
	case "official":
		if !strings.HasPrefix(ownerAndName, "aevixlang/") {
			return fmt.Errorf("official publisher is outside the Aevix namespace: %s", ownerAndName)
		}
	case "verified", "unverified":
	default:
		return fmt.Errorf("invalid publisher designation for catalog package %s", ownerAndName)
	}
	return nil
}

func validCatalogLockBinding(registry string, pin LockDep) error {
	qualified, ok := catalogManifestName(registry)
	if !ok || pin.Source != catalogLockPrefix+qualified {
		return fmt.Errorf("catalog source does not match the manifest dependency")
	}
	if err := verifyCatalogPinIdentity(qualified, pin.Version, pin.Rev, pin.ArchiveSHA, pin.Publisher); err != nil {
		return err
	}
	if !isSHA256Checksum(pin.Checksum) {
		return fmt.Errorf("catalog dependency %s has no pinned materialized-tree SHA-256", qualified)
	}
	return nil
}

func checkCatalogReleasePin(catalog *packageCatalog, qualified string, pin LockDep) (catalogRelease, error) {
	releases, err := catalog.versions(qualified)
	if err != nil {
		return catalogRelease{}, err
	}
	for _, release := range releases {
		if release.Version != pin.Version {
			continue
		}
		if release.Revoked {
			return catalogRelease{}, fmt.Errorf("catalog package %s@%s was revoked", qualified, pin.Version)
		}
		if release.Commit != pin.Rev || release.ArchiveSHA != pin.ArchiveSHA || release.Publisher != pin.Publisher {
			return catalogRelease{}, fmt.Errorf("catalog package %s@%s no longer matches the locked commit, digest or publisher", qualified, pin.Version)
		}
		return release, nil
	}
	return catalogRelease{}, fmt.Errorf("catalog package %s@%s is not listed", qualified, pin.Version)
}

func verifyOnlineCatalogPin(qualified string, pin LockDep) (catalogRelease, error) {
	key, err := hex.DecodeString(officialCatalogKeyHex)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return catalogRelease{}, fmt.Errorf("this build has no official package catalog trust key")
	}
	catalog, err := fetchOfficialCatalog(verifiedCatalogHTTP(), key, time.Now())
	if err != nil {
		return catalogRelease{}, err
	}
	return checkCatalogReleasePin(catalog, qualified, pin)
}
