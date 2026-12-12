package main

import (
	"archive/tar"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestVerifiedComponentsShareLLVMAndPreserveDefaultOnFailure(t *testing.T) {
	target := runtime.GOOS + "-" + runtime.GOARCH
	if target != "darwin-arm64" && target != "linux-amd64" {
		t.Skip("native component target")
	}
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(work, "test prefix")
	base := filepath.Join(prefix, "lib", "aevix")
	llvmPath := filepath.Join(work, "llvm.tar.gz")
	toolPath := "libexec/aevix/llvm/bin/opt"
	bundle := makeArchive(t, []testEntry{
		{"libexec/aevix/lib/libLLVM", 0644, tar.TypeReg, "old library"},
		{toolPath, 0755, tar.TypeReg, "verified tool"},
	})
	if err := os.WriteFile(llvmPath, bundle, 0600); err != nil {
		t.Fatal(err)
	}
	rawTree := filepath.Join(work, "tree")
	if err := os.Mkdir(rawTree, 0700); err != nil {
		t.Fatal(err)
	}
	if err := extract(strings.NewReader(string(bundle)), rawTree); err != nil {
		t.Fatal(err)
	}
	tree, err := llvmTreeDigest(rawTree)
	if err != nil {
		t.Fatal(err)
	}
	hashed := fmt.Sprintf("%x", sha256.Sum256(bundle))
	llvm := splitAsset{fmt.Sprintf("aevix-llvm-%s-%s.tar.gz", target, hashed), hashed, int64(len(bundle)), tree}
	pub, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	stage := func(action, version, suppliedLLVM string, tamper bool) error {
		p, digest := makeBundle(t, work, version, target, version)
		s, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		core := splitAsset{fmt.Sprintf("aevix-%s-%s-core.tar.gz", version, target), digest, s.Size(), ""}
		m := splitManifest{1, version, target, strings.Repeat("a", 64), core, llvm}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		sig := ed25519.Sign(signer, append([]byte(componentSignatureDomain), raw...))
		if tamper {
			sig[0] ^= 1
		}
		id := filepath.Join(work, version+".json")
		if err := os.WriteFile(id, raw, 0600); err != nil {
			t.Fatal(err)
		}
		var plan bytes.Buffer
		if !tamper && (version == "0.16.0" || version == "0.17.0") {
			if err := printComponentPlan(prefix, version, id, hex.EncodeToString(sig), hex.EncodeToString(pub), false, &plan); err != nil {
				return err
			}
			var want struct {
				NeedLLVM bool `json:"need_llvm"`
			}
			if err := json.Unmarshal(plan.Bytes(), &want); err != nil || want.NeedLLVM != (version == "0.16.0") {
				t.Fatalf("wrong plan for %s: %s (%v)", version, plan.String(), err)
			}
			if version == "0.16.0" {
				if _, err := os.Lstat(prefix); !os.IsNotExist(err) {
					t.Fatal("component plan created the prefix")
				}
			}
		}
		return installSignedComponents(action, prefix, version, p, suppliedLLVM, id,
			hex.EncodeToString(sig), hex.EncodeToString(pub), false)
	}
	if err := stage("install-components", "0.16.0", llvmPath, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(llvmPath); err != nil {
		t.Fatal(err)
	}
	if err := stage("stage-components", "0.17.0", "", false); err != nil {
		t.Fatal(err)
	}
	if err := stage("install-components", "0.18.0", "", true); err == nil {
		t.Fatal("accepted invalid component manifest signature")
	}
	one, err := os.Stat(filepath.Join(base, "versions", "0.16.0", toolPath))
	if err != nil {
		t.Fatal(err)
	}
	two, err := os.Stat(filepath.Join(base, "versions", "0.17.0", toolPath))
	if err != nil || !os.SameFile(one, two) || one.Mode().Perm()&0222 != 0 {
		t.Fatalf("installed releases do not use the same read-only LLVM file: %v", err)
	}
	receipts, err := os.ReadFile(filepath.Join(base, "versions", "0.17.0", ".archive-sha256"))
	if err != nil || string(receipts) != strings.Repeat("a", 64)+"\n" {
		t.Fatalf("split install lost the full release identity: %q (%v)", receipts, err)
	}
	bad := filepath.Join(work, "wrong-tool")
	if err := os.WriteFile(bad, []byte("tampered"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(bad, filepath.Join(base, "components", "llvm-"+tree, toolPath)); err != nil {
		t.Fatal(err)
	}
	if err := stage("install-components", "0.18.1", "", false); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("reused a damaged LLVM cache: %v", err)
	}
	if got, err := os.Readlink(filepath.Join(base, "current")); err != nil || got != filepath.Join("versions", "0.16.0") {
		t.Fatalf("default changed: %q (%v)", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(base, "versions", "0.16.0", toolPath)); err != nil || string(got) != "verified tool" {
		t.Fatalf("default tool changed: %q (%v)", got, err)
	}
}
