package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

type fakeReleaseTransport func(*http.Request) (*http.Response, error)

func (f fakeReleaseTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestVerifiedReleaseMetadataAndArchive(t *testing.T) {
	pub, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	version, target := "0.16.0", "darwin-arm64"
	base := releaseDownloadBase + "/v" + version + "/"
	archive := "aevix-" + version + "-" + target + ".tar.gz"
	content := []byte("signed fixture archive")
	digest := fmt.Sprintf("%x", sha256.Sum256(content))
	signature := ed25519.Sign(signer, []byte("aevix-release-v1\n"+target+"\n"+version+"\n"+digest+"\n"))
	responses := map[string][]byte{
		latestReleaseAPI:                          []byte(`{"tag_name":"v0.16.0","draft":false,"prerelease":false}`),
		base + archive + ".sha256":                []byte(digest + "  " + archive + "\n"),
		base + "signature-" + target + ".ed25519": signature,
		base + archive:                            content,
	}
	client := &http.Client{Transport: fakeReleaseTransport(func(r *http.Request) (*http.Response, error) {
		b, ok := responses[r.URL.String()]
		status := http.StatusOK
		if !ok {
			status = http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(b)), ContentLength: int64(len(b))}, nil
	})}
	if v, err := discoverStableRelease(client); err != nil || v != version {
		t.Fatalf("discover %q (%v)", v, err)
	}
	release, err := loadReleaseAssets(client, pub, version, target)
	if err != nil || release.Archive != base+archive || release.SHA256 != digest || release.Signature != hex.EncodeToString(signature) {
		t.Fatalf("verified release = %+v (%v)", release, err)
	}
	var output bytes.Buffer
	// Metadata checks must work with no bundle route available.
	delete(responses, base+archive)
	if err := checkForUpdate(client, pub, "0.9.9", target, &output); err != nil ||
		!strings.Contains(output.String(), "0.16.0 is available") {
		t.Fatalf("check = %q (%v)", output.String(), err)
	}
	output.Reset()
	if err := checkForUpdate(client, pub, "0.16.0", target, &output); err != nil ||
		!strings.Contains(output.String(), "is up to date") {
		t.Fatalf("same version check = %q (%v)", output.String(), err)
	}
	responses[base+archive] = content
	dir := t.TempDir()
	path, err := stageReleaseDownload(client, release, dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, content) {
		t.Fatalf("downloaded %q (%v)", b, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	responses[base+archive] = []byte("substituted archive")
	if _, err := stageReleaseDownload(client, release, dir); err == nil {
		t.Fatal("accepted substituted archive")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("a bad download left partial files: %+v (%v)", files, err)
	}
	responses[base+archive+".sha256"] = []byte(strings.Repeat("a", 64) + "  " + archive)
	if _, err := loadReleaseAssets(client, pub, version, target); err == nil {
		t.Fatal("accepted a valid-looking digest that was not signed")
	}
	responses[latestReleaseAPI] = []byte(`{"tag_name":"v0.16.1-rc.1","prerelease":true}`)
	if _, err := discoverStableRelease(client); err == nil {
		t.Fatal("an explicit stable update check accepted a preview")
	}
}

func TestReleaseHTTPSOriginRestrictions(t *testing.T) {
	c := releaseHTTP(0)
	for _, address := range []string{
		"https://github.com/" + releaseRepo, "https://objects.githubusercontent.com/path",
		"https://release-assets.githubusercontent.com/path",
	} {
		u, err := url.Parse(address)
		if err != nil || !allowedReleaseURL(u) || c.CheckRedirect(&http.Request{URL: u}, nil) != nil {
			t.Fatalf("official release endpoint not recognized: %s (%v)", address, err)
		}
	}
	for _, address := range []string{
		"http://github.com/path", "https://unrelated.example/path", "https://github.com.unrelated.test/path",
		"https://fake:secret@github.com/path", "https://github.com:443/path",
	} {
		u, err := url.Parse(address)
		if err != nil || allowedReleaseURL(u) || c.CheckRedirect(&http.Request{URL: u}, nil) == nil {
			t.Fatalf("accepted unsafe origin %s (%v)", address, err)
		}
	}
}

func TestReleaseTrustRootMatchesDocumentedPublicKey(t *testing.T) {
	file, err := os.ReadFile("../../../docs/keys/aevix-release-ed25519.pub.pem")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := pem.Decode(file)
	if data == nil {
		t.Fatal("documented public key is not PEM")
	}
	key, err := x509.ParsePKIXPublicKey(data.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	pub, ok := key.(ed25519.PublicKey)
	if !ok || hex.EncodeToString(pub) != pinnedReleaseKeyHex {
		t.Fatal("embedded public key differs from the documented key")
	}
}
