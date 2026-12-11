//go:build ignore

// Signs a candidate with a disposable key for independent CI install tests.
// Never publish a signature produced by this command.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
)

func main() {
	if len(os.Args) != 4 && len(os.Args) != 6 {
		fmt.Fprintln(os.Stderr, "usage: test_release_signature.go TARGET VERSION ARCHIVE_SHA256 [COMPONENT_MANIFEST SIGNATURE_OUT]")
		os.Exit(2)
	}
	target, version, digest := os.Args[1], os.Args[2], os.Args[3]
	// The exact versioned archive is rehearsed only by the release-candidate job.
	releaseCandidateCI := os.Getenv("GITHUB_ACTIONS") == "true" &&
		os.Getenv("GITHUB_REPOSITORY") == "AevixLang/AevixLanguage" &&
		regexp.MustCompile(`^refs/heads/release/candidate(-[a-z0-9-]+)?$`).MatchString(os.Getenv("GITHUB_REF"))
	versionOK := regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+-(ci|rehearsal)$`).MatchString(version) ||
		(releaseCandidateCI && regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(version))
	if (target != "linux-amd64" && target != "darwin-arm64") ||
		!versionOK ||
		!regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(digest) {
		fmt.Fprintln(os.Stderr, "test signatures require a supported target, permitted CI or rehearsal version and lowercase SHA-256")
		os.Exit(2)
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(os.Args) == 6 {
		raw, err := os.ReadFile(os.Args[4])
		var id struct {
			Schema          int `json:"schema"`
			Version, Target string
			Full            string `json:"full_sha256"`
		}
		if err != nil || len(raw) > 16<<10 || json.Unmarshal(raw, &id) != nil ||
			id.Schema != 1 || id.Version != version || id.Target != target || id.Full != digest {
			fmt.Fprintln(os.Stderr, "split manifest does not describe the candidate archive")
			os.Exit(2)
		}
		sig := ed25519.Sign(private, append([]byte("aevix-components-v1\n"), raw...))
		if err := os.WriteFile(os.Args[5], []byte(fmt.Sprintf("%x %x\n", public, sig)), 0600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	message := []byte(fmt.Sprintf("aevix-release-v1\n%s\n%s\n%s\n", target, version, digest))
	fmt.Println(hex.EncodeToString(public), hex.EncodeToString(ed25519.Sign(private, message)))
}
