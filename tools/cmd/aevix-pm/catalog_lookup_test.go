package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCatalogLookupVerifiesAndShowsExplicitPublisherStatus(t *testing.T) {
	fixture, key, signer, now := testCatalog(t)
	release := fixture.Releases[1]
	release.Revoked = true
	release.Version = "2.0.0"
	fixture.Releases = append(fixture.Releases, release)
	data, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	signed := signTestCatalog(t, data, signer)
	client := &http.Client{Transport: catalogTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != officialCatalogURL {
			t.Fatalf("unexpected catalog URL %s", req.URL.String())
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(signed)), ContentLength: int64(len(signed))}, nil
	})}
	catalog, err := fetchOfficialCatalog(client, key, now)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := printCatalogMatches(&out, catalog, "OTHER/TeXt", false); err != nil ||
		!strings.Contains(out.String(), "other/text@2.0.0\tunverified publisher\trevoked") ||
		strings.Contains(out.String(), "aevixlang/text") {
		t.Fatalf("human lookup = %q (%v)", out.String(), err)
	}
	out.Reset()
	if err := printCatalogMatches(&out, catalog, "owner/no-such-package", true); err != nil || out.String() != "[]\n" {
		t.Fatalf("JSON lookup = %q (%v)", out.String(), err)
	}
	signed = []byte(`{"payload":"e30=","signature":"incorrect"}`)
	if _, err := fetchOfficialCatalog(client, key, now); err == nil {
		t.Fatal("looked up results without an authenticated catalog")
	}
}
