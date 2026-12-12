package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func testCatalog(t *testing.T) (packageCatalog, ed25519.PublicKey, ed25519.PrivateKey, time.Time) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	release := catalogRelease{
		Name: "aevixlang/text", Version: "1.2.0", Commit: strings.Repeat("a", 40),
		ArchiveSHA: strings.Repeat("b", 64), MinCompiler: "0.16.0", Publisher: "official",
	}
	earlier := release
	earlier.Version = "1.0.0"
	unverified := release
	unverified.Name, unverified.Publisher = "other/text", "unverified"
	return packageCatalog{1, now.Add(-time.Hour), now.Add(time.Hour), []catalogRelease{earlier, unverified, release}}, pub, priv, now
}

func signTestCatalog(t *testing.T, data []byte, key ed25519.PrivateKey) []byte {
	t.Helper()
	sig := ed25519.Sign(key, append([]byte(catalogDomain), data...))
	result, err := json.Marshal(signedPackageCatalog{data, hex.EncodeToString(sig)})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestSignedCatalogBindsVersionPublisherNamespaceAndArchive(t *testing.T) {
	fixture, pub, priv, now := testCatalog(t)
	raw, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	envelope := signTestCatalog(t, raw, priv)
	c, err := openSignedCatalog(envelope, pub, now)
	if err != nil {
		t.Fatal(err)
	}
	official, err := c.versions("AevixLang/Text")
	if err != nil || len(official) != 2 || official[0].Version != "1.2.0" || official[0].Publisher != "official" ||
		official[0].archiveURL() != "https://github.com/aevixlang/text/releases/download/v1.2.0/aevix-package.tar.gz" {
		t.Fatalf("unexpected versions %+v (%v)", official, err)
	}
	if _, err := c.versions("text"); err == nil {
		t.Fatal("an unqualified name must not select an arbitrary owner")
	}
	if official[0].permitInstall("0.16.0", false) != nil ||
		official[0].permitInstall("0.15.0", true) == nil ||
		official[0].permitInstall("development", true) == nil {
		t.Fatal("compiler gate crossed incorrectly")
	}
	other, err := c.versions("other/text")
	if err != nil || len(other) != 1 || other[0].permitInstall("0.16.0", false) == nil ||
		other[0].permitInstall("0.16.0", true) != nil {
		t.Fatalf("unverified publisher bypassed opt-in: %+v (%v)", other, err)
	}
	other[0].Revoked = true
	if other[0].permitInstall("0.16.0", true) == nil {
		t.Fatal("revocation ignored")
	}
	if _, err := openSignedCatalog(envelope, pub, fixture.Expires); err == nil {
		t.Fatal("expired catalog accepted")
	}
	foreign, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openSignedCatalog(envelope, foreign, now); err == nil {
		t.Fatal("catalog accepted with foreign key")
	}
	var tampered signedPackageCatalog
	if err := json.Unmarshal(envelope, &tampered); err != nil {
		t.Fatal(err)
	}
	tampered.Payload[0] = ' '
	altered, _ := json.Marshal(tampered)
	if _, err := openSignedCatalog(altered, pub, now); err == nil {
		t.Fatal("catalog accepted after its signed payload changed")
	}
}

func TestSignedCatalogStillRejectsInvalidMetadata(t *testing.T) {
	cases := map[string]func(*packageCatalog){
		"wrong namespace": func(c *packageCatalog) { c.Releases[1].Publisher = "official" },
		"duplicate":       func(c *packageCatalog) { c.Releases = append(c.Releases, c.Releases[0]) },
		"bad digest":      func(c *packageCatalog) { c.Releases[0].ArchiveSHA = "not-a-digest" },
		"bad identity":    func(c *packageCatalog) { c.Releases[0].Name = "owner/../../bad" },
		"bad version":     func(c *packageCatalog) { c.Releases[0].Version = "1.2.0/extra" },
		"bad commit":      func(c *packageCatalog) { c.Releases[0].Commit = "main" },
		"future issue":    func(c *packageCatalog) { c.IssuedAt = c.IssuedAt.Add(90 * time.Minute) },
		"long envelope":   func(c *packageCatalog) { c.Expires = c.Expires.Add(31 * 24 * time.Hour) },
	}
	for name, modify := range cases {
		t.Run(name, func(t *testing.T) {
			fixture, pub, priv, now := testCatalog(t)
			modify(&fixture)
			raw, err := json.Marshal(fixture)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := openSignedCatalog(signTestCatalog(t, raw, priv), pub, now); err == nil {
				t.Fatal("signed invalid metadata accepted")
			}
		})
	}
}
