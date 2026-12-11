package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"
)

const catalogDomain = "aevix-package-catalog-v1\n"
const maxCatalogBytes = 2 << 20
const maxCatalogEnvelopeBytes = maxCatalogBytes*4/3 + 1024
const catalogMaxEntries = 8192
const catalogMaxLifetime = 30 * 24 * time.Hour

var catalogIdentityPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,38}/[a-z0-9][a-z0-9_-]{0,63}$`)
var catalogVersionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})$`)
var catalogCommitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
var catalogSHA256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type catalogRelease struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Commit      string `json:"commit"`
	ArchiveSHA  string `json:"archive_sha256"`
	MinCompiler string `json:"min_compiler"`
	Publisher   string `json:"publisher"`
	Revoked     bool   `json:"revoked,omitempty"`
}

type packageCatalog struct {
	Schema   int              `json:"schema"`
	IssuedAt time.Time        `json:"issued_at"`
	Expires  time.Time        `json:"expires_at"`
	Releases []catalogRelease `json:"releases"`
}

type signedPackageCatalog struct {
	Payload   []byte `json:"payload"`
	Signature string `json:"signature"`
}

func openSignedCatalog(envelope []byte, key ed25519.PublicKey, now time.Time) (*packageCatalog, error) {
	if len(key) != ed25519.PublicKeySize {
		return nil, errors.New("no valid trust key configured for the package catalog")
	}
	if len(envelope) > maxCatalogEnvelopeBytes {
		return nil, errors.New("package catalog exceeds the size limit")
	}
	var signed signedPackageCatalog
	if err := decodeCatalogJSON(envelope, &signed); err != nil {
		return nil, fmt.Errorf("package catalog envelope: %w", err)
	}
	if len(signed.Payload) == 0 || len(signed.Payload) > maxCatalogBytes {
		return nil, errors.New("invalid package catalog payload length")
	}
	signature, err := hex.DecodeString(signed.Signature)
	if err != nil || len(signature) != ed25519.SignatureSize ||
		!ed25519.Verify(key, append([]byte(catalogDomain), signed.Payload...), signature) {
		return nil, errors.New("invalid package catalog signature")
	}
	var catalog packageCatalog
	if err := decodeCatalogJSON(signed.Payload, &catalog); err != nil {
		return nil, fmt.Errorf("package catalog payload: %w", err)
	}
	if err := catalog.validate(now); err != nil {
		return nil, err
	}
	return &catalog, nil
}

func decodeCatalogJSON(raw []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("unexpected data after the package catalog JSON")
	}
	return nil
}

func (c packageCatalog) validate(now time.Time) error {
	if c.Schema != 1 {
		return fmt.Errorf("unsupported package catalog schema %d", c.Schema)
	}
	if c.IssuedAt.IsZero() || c.Expires.IsZero() || !c.IssuedAt.Before(c.Expires) ||
		c.Expires.Sub(c.IssuedAt) > catalogMaxLifetime || c.IssuedAt.After(now.Add(5*time.Minute)) {
		return errors.New("invalid package catalog issue or expiry time")
	}
	if !now.Before(c.Expires) {
		return errors.New("package catalog has expired")
	}
	if c.Releases == nil || len(c.Releases) > catalogMaxEntries {
		return errors.New("invalid number of package catalog entries")
	}
	seen := map[string]bool{}
	for _, entry := range c.Releases {
		if !catalogIdentityPattern.MatchString(entry.Name) ||
			!catalogVersionPattern.MatchString(entry.Version) ||
			!catalogVersionPattern.MatchString(entry.MinCompiler) ||
			!catalogCommitPattern.MatchString(entry.Commit) ||
			!catalogSHA256Pattern.MatchString(entry.ArchiveSHA) {
			return fmt.Errorf("invalid identity, version or checksum in package catalog entry %q", entry.Name)
		}
		switch entry.Publisher {
		case "verified", "unverified":
		case "official":
			if !strings.HasPrefix(entry.Name, "aevixlang/") {
				return fmt.Errorf("official publisher is outside the Aevix namespace: %s", entry.Name)
			}
		default:
			return fmt.Errorf("invalid publisher designation for %s", entry.Name)
		}
		id := entry.Name + "@" + entry.Version
		if seen[id] {
			return fmt.Errorf("duplicate immutable release %s in package catalog", id)
		}
		seen[id] = true
	}
	return nil
}

func (c packageCatalog) versions(name string) ([]catalogRelease, error) {
	name = strings.ToLower(name)
	if !catalogIdentityPattern.MatchString(name) {
		return nil, errors.New("use a qualified package name (owner/name)")
	}
	found := []catalogRelease{}
	for _, entry := range c.Releases {
		if entry.Name == name {
			found = append(found, entry)
		}
	}
	sort.Slice(found, func(i, j int) bool {
		a, _ := parseVersion(found[i].Version)
		b, _ := parseVersion(found[j].Version)
		return b.Less(a)
	})
	return found, nil
}

func (r catalogRelease) archiveURL() string {
	return fmt.Sprintf("https://github.com/%s/releases/download/v%s/aevix-package.tar.gz", r.Name, r.Version)
}

func (r catalogRelease) permitInstall(compiler string, allowUnverified bool) error {
	if r.Revoked {
		return fmt.Errorf("%s@%s was revoked in the signed package catalog", r.Name, r.Version)
	}
	if r.Publisher == "unverified" && !allowUnverified {
		return fmt.Errorf("publisher of %s is unverified; explicitly accept unverified publishers to install", r.Name)
	}
	// The package catalog v1 supports exact stable release numbers only.
	// An unstamped development build cannot claim an arbitrary capability level.
	if !catalogVersionPattern.MatchString(compiler) {
		return errors.New("catalog installation requires a compiler with a known release version")
	}
	current, _ := parseVersion(compiler)
	minimum, _ := parseVersion(r.MinCompiler)
	if current.Less(minimum) {
		return fmt.Errorf("%s@%s requires Aevix %s or newer", r.Name, r.Version, r.MinCompiler)
	}
	return nil
}
