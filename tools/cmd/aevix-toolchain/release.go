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
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const releaseRepo = "AevixLang/AevixLanguage"
const releaseDownloadBase = "https://github.com/" + releaseRepo + "/releases/download"
const latestReleaseAPI = "https://api.github.com/repos/" + releaseRepo + "/releases/latest"

// Raw Ed25519 public key from docs/keys/aevix-release-ed25519.pub.pem.
const pinnedReleaseKeyHex = "56ecf59a228709987f56a51265979909674020fe78b21068204938c7f97b5708"
const maxDownloadedArchive = 2 << 30

var stableReleaseVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})$`)
var releaseHashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type releaseAssets struct {
	Version, Target, Archive, SHA256, Signature string
}

func allowedReleaseURL(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() {
		return false
	}
	switch u.Hostname() {
	case "github.com", "api.github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com",
		"github-releases.githubusercontent.com":
		return true
	}
	return false
}

func releaseHTTP(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(req *http.Request, chain []*http.Request) error {
		if len(chain) >= 5 || !allowedReleaseURL(req.URL) {
			return errors.New("unapproved release download redirect")
		}
		return nil
	}}
}

func releaseGET(client *http.Client, address string, limit int64, dst io.Writer) error {
	u, err := url.Parse(address)
	if err != nil || !allowedReleaseURL(u) {
		return errors.New("unapproved release download URL")
	}
	req, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "aevix-toolchain")
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("release download returned HTTP %d for %s", resp.StatusCode, u.Path)
	}
	if resp.ContentLength > limit {
		return errors.New("release download is too large")
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return errors.New("release download exceeded its length limit")
	}
	return nil
}

func discoverStableRelease(client *http.Client) (string, error) {
	var data bytes.Buffer
	if err := releaseGET(client, latestReleaseAPI, 1<<20, &data); err != nil {
		return "", err
	}
	var info struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.Unmarshal(data.Bytes(), &info); err != nil {
		return "", fmt.Errorf("invalid release discovery response: %w", err)
	}
	version, ok := strings.CutPrefix(info.Tag, "v")
	if !ok || !stableReleaseVersion.MatchString(version) || info.Draft || info.Prerelease {
		return "", errors.New("latest release is not a stable Aevix release")
	}
	// The API is a discovery source, not a trust root. Callers must subsequently
	// verify this exact candidate with loadReleaseAssets before relying on it.
	return version, nil
}

func loadReleaseAssets(client *http.Client, key ed25519.PublicKey, version, target string) (releaseAssets, error) {
	result := releaseAssets{}
	if !stableReleaseVersion.MatchString(version) || target != "darwin-arm64" && target != "linux-amd64" {
		return result, errors.New("expected an exact stable release and supported target")
	}
	if len(key) != ed25519.PublicKeySize {
		return result, errors.New("invalid pinned release key")
	}
	base := releaseDownloadBase + "/v" + version + "/"
	archive := "aevix-" + version + "-" + target + ".tar.gz"
	var sidecar, signature bytes.Buffer
	if err := releaseGET(client, base+archive+".sha256", 512, &sidecar); err != nil {
		return result, err
	}
	fields := strings.Fields(sidecar.String())
	if len(fields) != 2 || !releaseHashPattern.MatchString(fields[0]) || fields[1] != archive {
		return result, errors.New("invalid release archive digest sidecar")
	}
	if err := releaseGET(client, base+"signature-"+target+".ed25519", ed25519.SignatureSize, &signature); err != nil {
		return result, err
	}
	identity := "aevix-release-v1\n" + target + "\n" + version + "\n" + fields[0] + "\n"
	if signature.Len() != ed25519.SignatureSize || !ed25519.Verify(key, []byte(identity), signature.Bytes()) {
		return result, errors.New("release signature does not match the requested version, target and archive digest")
	}
	return releaseAssets{version, target, base + archive, fields[0], hex.EncodeToString(signature.Bytes())}, nil
}

// Download to a private, caller-owned scratch directory. An incomplete or
// modified download is never returned as an installable archive.
func stageReleaseDownload(client *http.Client, release releaseAssets, dir string) (string, error) {
	if !filepath.IsAbs(dir) || !releaseHashPattern.MatchString(release.SHA256) {
		return "", errors.New("invalid release download destination or digest")
	}
	file, err := os.CreateTemp(dir, ".aevix-download-")
	if err != nil {
		return "", err
	}
	defer file.Close()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(file.Name())
		}
	}()
	hasher := sha256.New()
	if err := releaseGET(client, release.Archive, maxDownloadedArchive, io.MultiWriter(file, hasher)); err != nil {
		return "", err
	}
	if hex.EncodeToString(hasher.Sum(nil)) != release.SHA256 {
		return "", errors.New("downloaded release archive has the wrong SHA-256")
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	keep = true
	return file.Name(), nil
}

// An update check never downloads the bundle and never changes installations.
func printUpdateCheck(base string, out io.Writer) error {
	current, err := defaultVersion(base)
	if err != nil {
		return err
	}
	trusted, err := hex.DecodeString(pinnedReleaseKeyHex)
	if err != nil {
		return errors.New("invalid trust root in the launcher")
	}
	return checkForUpdate(releaseHTTP(25*time.Second), trusted, current, runtime.GOOS+"-"+runtime.GOARCH, out)
}

func checkForUpdate(client *http.Client, key ed25519.PublicKey, current, target string, out io.Writer) error {
	if !stableReleaseVersion.MatchString(current) {
		return errors.New("update checks require a stable default toolchain")
	}
	latest, err := discoverStableRelease(client)
	if err != nil {
		return fmt.Errorf("discover latest stable Aevix: %w", err)
	}
	if _, err := loadReleaseAssets(client, key, latest, target); err != nil {
		return fmt.Errorf("verify latest stable Aevix: %w", err)
	}
	if stableVersionLess(current, latest) {
		_, err = fmt.Fprintf(out, "Aevix %s is available (default: %s); no files changed.\n", latest, current)
	} else if stableVersionLess(latest, current) {
		_, err = fmt.Fprintf(out, "Default Aevix %s is newer than the latest published %s; no files changed.\n", current, latest)
	} else {
		_, err = fmt.Fprintf(out, "Aevix %s is up to date; no files changed.\n", current)
	}
	return err
}

// Inputs have already passed stableReleaseVersion.
func stableVersionLess(a, b string) bool {
	aa, bb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range aa {
		x, _ := strconv.Atoi(aa[i])
		y, _ := strconv.Atoi(bb[i])
		if x != y {
			return x < y
		}
	}
	return false
}
