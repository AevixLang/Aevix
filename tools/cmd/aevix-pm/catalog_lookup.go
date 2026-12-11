package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const officialCatalogURL = "https://raw.githubusercontent.com/AevixLang/AevixLanguage/package-catalog/catalog.json"

// Stamped by the release build from the independently published catalog
// public key. An unstamped build must not substitute a key from the network.
var officialCatalogKeyHex string

const catalogSearchUsage = "usage: aevix pkg search OWNER/NAME [--json]"

func cmdCatalogSearch(args []string) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println(catalogSearchUsage)
		return nil
	}
	if len(args) < 1 || len(args) > 2 || len(args) == 2 && args[1] != "--json" ||
		!catalogIdentityPattern.MatchString(strings.ToLower(args[0])) {
		return errors.New(catalogSearchUsage)
	}
	key, err := hex.DecodeString(officialCatalogKeyHex)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("this build has no official package catalog trust key")
	}
	catalog, err := fetchOfficialCatalog(verifiedCatalogHTTP(), key, time.Now())
	if err != nil {
		return err
	}
	return printCatalogMatches(os.Stdout, catalog, args[0], len(args) == 2)
}

func fetchOfficialCatalog(client *http.Client, key ed25519.PublicKey, now time.Time) (*packageCatalog, error) {
	resp, err := registryResponse(client, officialCatalogURL, "signed package catalog", maxCatalogEnvelopeBytes)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var payload bytes.Buffer
	if err := copyRegistryBody(&payload, resp.Body, "signed package catalog", maxCatalogEnvelopeBytes); err != nil {
		return nil, err
	}
	return openSignedCatalog(payload.Bytes(), key, now)
}

func printCatalogMatches(out io.Writer, catalog *packageCatalog, name string, machine bool) error {
	matches, err := catalog.versions(name)
	if err != nil {
		return err
	}
	if machine {
		return json.NewEncoder(out).Encode(matches)
	}
	if len(matches) == 0 {
		_, err := fmt.Fprintf(out, "No releases for %s in the signed catalog.\n", strings.ToLower(name))
		return err
	}
	for _, entry := range matches {
		health := "available"
		if entry.Revoked {
			health = "revoked"
		}
		if _, err := fmt.Fprintf(out, "%s@%s\t%s publisher\t%s\tAevix >= %s\n",
			entry.Name, entry.Version, entry.Publisher, health, entry.MinCompiler); err != nil {
			return err
		}
	}
	return nil
}
