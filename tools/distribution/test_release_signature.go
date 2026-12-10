//go:build ignore

// Signs a candidate with a disposable key for independent CI install tests.
// Never use this command to sign artifacts that will be published.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
)

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: test_release_signature.go TARGET VERSION ARCHIVE_SHA256")
		os.Exit(2)
	}
	target, version, digest := os.Args[1], os.Args[2], os.Args[3]
	if (target != "linux-amd64" && target != "darwin-arm64") ||
		!regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+-(ci|rehearsal)$`).MatchString(version) ||
		!regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(digest) {
		fmt.Fprintln(os.Stderr, "test signatures require a supported target, rehearsal version and lowercase SHA-256")
		os.Exit(2)
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	message := []byte(fmt.Sprintf("aevix-release-v1\n%s\n%s\n%s\n", target, version, digest))
	fmt.Println(hex.EncodeToString(public), hex.EncodeToString(ed25519.Sign(private, message)))
}
