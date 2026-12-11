package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type testEntry struct {
	name string
	mode int64
	kind byte
	data string
}

func makeArchive(t *testing.T, entries []testEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	g := gzip.NewWriter(&b)
	w := tar.NewWriter(g)
	for _, e := range entries {
		if err := w.WriteHeader(&tar.Header{Name: e.name, Size: int64(len(e.data)), Mode: e.mode, Typeflag: e.kind, Linkname: "../../outside"}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func makeBundle(t *testing.T, dir, version, target, contents string, extras ...testEntry) (string, string) {
	t.Helper()
	es := []testEntry{{"share/aevix/install.json", 0644, tar.TypeReg,
		fmt.Sprintf(`{"schema":1,"version":%q,"target":%q}`, version, target)}}
	for _, name := range commands {
		es = append(es, testEntry{"bin/" + name, 0755, tar.TypeReg, contents})
	}
	data := makeArchive(t, append(es, extras...))
	p := filepath.Join(dir, version+"-"+contents+".tar.gz")
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	return p, fmt.Sprintf("%x", sha256.Sum256(data))
}
func TestInstallRollbackAndCollision(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native installer platform")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(base, "prefix with spaces")
	target := runtime.GOOS + "-" + runtime.GOARCH
	oldArchive, oldDigest := makeBundle(t, base, "0.9.9", target, "one")
	newArchive, newDigest := makeBundle(t, base, "0.10.0", target, "two")
	wrong, wrongDigest := makeBundle(t, base, "0.11.0", "wrong-target", "bad")
	verify := func(want string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(prefix, "bin", "aevix"))
		if err != nil || string(b) != want {
			t.Fatalf("active executable = %q, %v; want %q", b, err, want)
		}
	}
	install := func(version, archive, sha string) error { return run("install", prefix, version, archive, sha, false) }
	if err := install("0.9.9", oldArchive, oldDigest); err != nil {
		t.Fatal(err)
	}
	verify("one")
	if err := install("0.10.0", newArchive, oldDigest); err == nil {
		t.Fatal("accepted wrong digest")
	}
	if err := install("0.11.0", wrong, wrongDigest); err == nil {
		t.Fatal("accepted wrong target")
	}
	verify("one")
	if err := install("0.10.0", newArchive, newDigest); err != nil {
		t.Fatal(err)
	}
	verify("two")
	if err := runConditional("switch", prefix, "0.9.9", "", "", false, "0.9.9"); err == nil {
		t.Fatal("parallel change to the default was overwritten")
	}
	verify("two")
	if err := install("0.10.0", newArchive, newDigest); err != nil {
		t.Fatal(err)
	}
	if err := run("switch", prefix, "0.9.9", "", "", false); err != nil {
		t.Fatal(err)
	}
	verify("one")
	if err := run("uninstall", prefix, "", "", "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(prefix, "bin", "aevix")); !os.IsNotExist(err) {
		t.Fatal("uninstall kept command")
	}
	conflict := filepath.Join(prefix, "bin", "aevix")
	if err := os.WriteFile(conflict, []byte("foreign"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := install("0.10.0", newArchive, newDigest); err == nil {
		t.Fatal("overwrote foreign command")
	}
	verify("foreign")
}
func TestExtractorRejectsEscapesAndSpecialFiles(t *testing.T) {
	for _, e := range []testEntry{
		{"bin/../bad", 0755, tar.TypeReg, "bad"},
		{"/bin/bad", 0755, tar.TypeReg, "bad"},
		{"bin/bad", 0755, tar.TypeSymlink, ""},
		{"bin/bad", 0755, tar.TypeLink, ""},
		{"bin/bad", 0755, tar.TypeFifo, ""},
	} {
		if err := extract(bytes.NewReader(makeArchive(t, []testEntry{e})), t.TempDir()); err == nil {
			t.Errorf("accepted %+v", e)
		}
	}
}
func TestSignatureAuthenticatesIdentity(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("ab", 32)
	sig := ed25519.Sign(priv, []byte(releaseIdentity("0.10.0", digest)))
	if err := verifySignature("0.10.0", digest, hex.EncodeToString(pub), hex.EncodeToString(sig)); err != nil {
		t.Fatal(err)
	}
	if err := verifySignature("0.10.1", digest, hex.EncodeToString(pub), hex.EncodeToString(sig)); err == nil {
		t.Fatal("accepted substituted version")
	}
}

func TestStagePreservesDefault(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native installer platform")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(base, "staged prefix")
	target := runtime.GOOS + "-" + runtime.GOARCH
	old, shaOld := makeBundle(t, base, "0.15.0", target, "previous")
	next, shaNext := makeBundle(t, base, "0.16.0", target, "next")
	active := filepath.Join(prefix, "bin", "aevix")
	assertContents := func(path, want string) {
		t.Helper()
		contents, err := os.ReadFile(path)
		if err != nil || string(contents) != want {
			t.Fatalf("%s = %q, %v; want %q", path, contents, err, want)
		}
	}
	if err := run("stage", prefix, "0.15.0", old, shaOld, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(active); !os.IsNotExist(err) {
		t.Fatalf("first stage must not create active command: %v", err)
	}
	if err := run("switch", prefix, "0.15.0", "", "", false); err != nil {
		t.Fatal(err)
	}
	assertContents(active, "previous")
	if err := run("stage", prefix, "0.16.0", next, shaOld, false); err == nil {
		t.Fatal("accepted wrong digest")
	}
	assertContents(active, "previous")
	if err := run("stage", prefix, "0.16.0", next, shaNext, false); err != nil {
		t.Fatal(err)
	}
	assertContents(active, "previous")
	assertContents(filepath.Join(prefix, "lib", "aevix", "versions", "0.16.0", "bin", "aevix"), "next")
	if err := run("switch", prefix, "0.16.0", "", "", false); err != nil {
		t.Fatal(err)
	}
	assertContents(active, "next")
	if err := run("switch", prefix, "0.15.0", "", "", false); err != nil {
		t.Fatal(err)
	}
	assertContents(active, "previous")
}

func TestManagedLauncherMigratesLegacyAndSurvivesRollback(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native installer platform")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(base, "with spaces")
	target := runtime.GOOS + "-" + runtime.GOARCH
	old, oldDigest := makeBundle(t, base, "0.15.0", target, "old")
	next, nextDigest := makeBundle(t, base, "0.16.0", target, "next",
		testEntry{"bin/aevix-toolchain", 0755, tar.TypeReg, "stable launcher"},
		testEntry{"bin/aevix-install", 0755, tar.TypeReg, "managed installer"})
	install := func(action, version, archive, sha string) {
		t.Helper()
		if err := run(action, prefix, version, archive, sha, false); err != nil {
			t.Fatal(err)
		}
	}
	read := func(rel, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(prefix, rel))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q (%v), want %q", rel, got, err, want)
		}
	}
	install("install", "0.15.0", old, oldDigest)
	read("bin/aevix", "old")
	install("stage", "0.16.0", next, nextDigest)
	read("bin/aevix", "old")
	install("switch", "0.16.0", "", "")
	read("bin/aevix", "stable launcher")
	read("lib/aevix/installer", "managed installer")
	read("bin/aevix-pm", "next")
	if target, err := os.Readlink(filepath.Join(prefix, "bin", "aevix")); err != nil || target != launcherLink() {
		t.Fatalf("stable command link = %q (%v)", target, err)
	}
	install("switch", "0.15.0", "", "")
	read("bin/aevix", "stable launcher")
	read("lib/aevix/installer", "managed installer")
	read("bin/aevix-pm", "old")
	install("uninstall", "", "", "")
	if _, err := os.Lstat(filepath.Join(prefix, "bin", "aevix")); !os.IsNotExist(err) {
		t.Fatalf("uninstall left link: %v", err)
	}
	// The managed launcher and both versions remain reusable without a download.
	install("switch", "0.15.0", "", "")
	read("bin/aevix", "stable launcher")
	read("lib/aevix/versions/0.16.0/bin/aevix", "next")
}
