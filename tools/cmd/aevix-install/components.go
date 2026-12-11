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
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

const componentSignatureDomain = "aevix-components-v1\n"
const llvmTreeDomain = "aevix-llvm-tree-v1\n"

var llvmComponentPaths = []string{"libexec/aevix/lib", "libexec/aevix/llvm"}
var componentDigestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type splitAsset struct {
	Asset      string `json:"asset"`
	SHA256     string `json:"sha256"`
	Bytes      int64  `json:"bytes"`
	TreeSHA256 string `json:"tree_sha256,omitempty"`
}

type splitManifest struct {
	Schema     int        `json:"schema"`
	Version    string     `json:"version"`
	Target     string     `json:"target"`
	FullSHA256 string     `json:"full_sha256"`
	Core       splitAsset `json:"core"`
	LLVM       splitAsset `json:"llvm"`
}

func verifySplitManifest(raw, signature []byte, key ed25519.PublicKey, version, target string) (splitManifest, error) {
	var manifest splitManifest
	if len(raw) > 16<<10 || len(signature) != ed25519.SignatureSize || len(key) != ed25519.PublicKeySize ||
		!ed25519.Verify(key, append([]byte(componentSignatureDomain), raw...), signature) {
		return manifest, errors.New("invalid or untrusted split component signature")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&manifest); err != nil {
		return manifest, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return manifest, errors.New("unexpected data after split manifest")
	}
	if manifest.Schema != 1 || !validVersion.MatchString(version) || manifest.Version != version ||
		manifest.Target != target || target != "darwin-arm64" && target != "linux-amd64" {
		return manifest, errors.New("split package version or target mismatch")
	}
	if manifest.Core.Asset != fmt.Sprintf("aevix-%s-%s-core.tar.gz", version, target) ||
		manifest.LLVM.Asset != fmt.Sprintf("aevix-llvm-%s-%s.tar.gz", target, manifest.LLVM.SHA256) ||
		!componentDigestPattern.MatchString(manifest.LLVM.TreeSHA256) ||
		!componentDigestPattern.MatchString(manifest.FullSHA256) || manifest.Core.TreeSHA256 != "" {
		return manifest, errors.New("invalid split package component identity")
	}
	for _, asset := range []splitAsset{manifest.Core, manifest.LLVM} {
		if !componentDigestPattern.MatchString(asset.SHA256) || asset.Bytes <= 0 || asset.Bytes > maxArchive {
			return manifest, fmt.Errorf("invalid signed component size or checksum for %s", asset.Asset)
		}
	}
	return manifest, nil
}

func llvmTreeDigest(root string) (string, error) {
	paths := map[string]fs.FileInfo{}
	for _, prefix := range llvmComponentPaths {
		dir := filepath.Join(root, filepath.FromSlash(prefix))
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return "", fmt.Errorf("missing LLVM component tree %s", prefix)
		}
		if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if len(paths) >= 25000 || strings.ContainsAny(rel, "\\\r\n\x00") {
				return errors.New("unsafe or excessive LLVM component paths")
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			paths[rel] = info
			return nil
		}); err != nil {
			return "", err
		}
	}
	sorted := make([]string, 0, len(paths))
	for p := range paths {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	sum := sha256.New()
	_, _ = io.WriteString(sum, llvmTreeDomain)
	var total int64
	for _, rel := range sorted {
		st := paths[rel]
		if st.IsDir() {
			_, _ = fmt.Fprintf(sum, "D %s\n", rel)
			continue
		}
		if !st.Mode().IsRegular() || st.Size() < 0 || st.Size() > maxExtract-total {
			return "", fmt.Errorf("invalid LLVM component file %s", rel)
		}
		total += st.Size()
		value, err := digestComponentFile(filepath.Join(root, filepath.FromSlash(rel)), st)
		if err != nil {
			return "", err
		}
		exec := 0
		if st.Mode().Perm()&0100 != 0 {
			exec = 1
		}
		_, _ = fmt.Fprintf(sum, "F %s %d %d %s\n", rel, exec, st.Size(), value)
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func digestComponentFile(path string, expected fs.FileInfo) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !os.SameFile(expected, before) || expected.Size() != before.Size() {
		return "", fmt.Errorf("component file changed before hashing: %s", path)
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, before.Size()+1))
	if err != nil || n != before.Size() {
		return "", fmt.Errorf("component file changed while hashing: %s", path)
	}
	after, err := f.Stat()
	if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) ||
		after.Mode() != before.Mode() {
		return "", fmt.Errorf("component file changed while hashing: %s", path)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func unpackVerifiedComponent(base, input, target string, asset splitAsset) error {
	original, err := os.Lstat(input)
	if err != nil || !original.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular component archive", input)
	}
	source, err := os.Open(input)
	if err != nil {
		return err
	}
	defer source.Close()
	fi, err := source.Stat()
	if err != nil || !os.SameFile(original, fi) || !fi.Mode().IsRegular() || fi.Size() != asset.Bytes {
		return fmt.Errorf("%s does not match the signed archive size", asset.Asset)
	}
	snapshot, err := os.CreateTemp(base, ".verify-component-")
	if err != nil {
		return err
	}
	defer os.Remove(snapshot.Name())
	defer snapshot.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(snapshot, h), io.LimitReader(source, asset.Bytes+1))
	if err != nil || n != asset.Bytes || hex.EncodeToString(h.Sum(nil)) != asset.SHA256 {
		return fmt.Errorf("%s does not match the signed archive SHA-256", asset.Asset)
	}
	if _, err := snapshot.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return extract(snapshot, target)
}

func verifyLLVMPaths(root string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == root {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "libexec" || rel == "libexec/aevix" {
			if !d.IsDir() {
				return fmt.Errorf("invalid LLVM parent directory %q", rel)
			}
			return nil
		}
		for _, prefix := range llvmComponentPaths {
			if rel == prefix || strings.HasPrefix(rel, prefix+"/") {
				if d.IsDir() || d.Type().IsRegular() {
					return nil
				}
			}
		}
		return fmt.Errorf("unexpected path in the LLVM component: %s", rel)
	})
}

func verifiedSharedLLVM(base string, asset splitAsset) (string, bool, error) {
	components := filepath.Join(base, "components")
	target := filepath.Join(components, "llvm-"+asset.TreeSHA256)
	parent, err := os.Lstat(components)
	if errors.Is(err, fs.ErrNotExist) {
		return target, false, nil
	}
	if err != nil || !parent.IsDir() || parent.Mode().Perm()&0o022 != 0 {
		return "", false, errors.New("untrusted shared component directory")
	}
	st, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return target, false, nil
	}
	if err != nil || !st.IsDir() {
		return "", false, fmt.Errorf("LLVM cache is not a real directory: %s", target)
	}
	if err := verifyLLVMPaths(target); err != nil {
		return "", false, err
	}
	tree, err := llvmTreeDigest(target)
	if err != nil || tree != asset.TreeSHA256 {
		return "", false, errors.New("shared LLVM component is damaged; reinstall the verified full bundle or repair the component")
	}
	return target, true, nil
}

func ensureSharedLLVM(base, archive string, asset splitAsset) (string, error) {
	components := filepath.Join(base, "components")
	target, found, err := verifiedSharedLLVM(base, asset)
	if err != nil || found {
		return target, err
	}
	if archive == "" {
		return "", errors.New("this verified LLVM component is not cached; pass its signed archive with --llvm")
	}
	work, err := os.MkdirTemp(components, ".llvm-stage-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	if err := unpackVerifiedComponent(base, archive, work, asset); err != nil {
		return "", err
	}
	if err := verifyLLVMPaths(work); err != nil {
		return "", err
	}
	if tree, err := llvmTreeDigest(work); err != nil || tree != asset.TreeSHA256 {
		return "", errors.New("LLVM component contents do not match the signed tree")
	}
	// Files can share one inode safely for ordinary read/execute use while
	// retaining their version-relative native loader paths. Do not chmod a
	// shared file after linking it or remove a component referenced by a version.
	if err := filepath.WalkDir(work, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		s, err := d.Info()
		if err != nil {
			return err
		}
		return os.Chmod(path, s.Mode().Perm()&0555)
	}); err != nil {
		return "", err
	}
	// Installed version roots below this prefix need to read these files,
	// including standard user launches for a system installation.
	if err := os.Chmod(work, 0755); err != nil {
		return "", err
	}
	if err := os.Rename(work, target); err != nil {
		return "", err
	}
	return target, nil
}

func linkSharedLLVM(component, core string) error {
	for _, prefix := range llvmComponentPaths {
		from, to := filepath.Join(component, filepath.FromSlash(prefix)), filepath.Join(core, filepath.FromSlash(prefix))
		if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("core archive unexpectedly contains LLVM path %s", prefix)
		}
		if err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(from, path)
			if err != nil {
				return err
			}
			dst := filepath.Join(to, rel)
			if d.IsDir() {
				return os.MkdirAll(dst, 0755)
			}
			if !d.Type().IsRegular() {
				return fmt.Errorf("unexpected LLVM component entry: %s", path)
			}
			return os.Link(path, dst)
		}); err != nil {
			return err
		}
	}
	return nil
}

func openSignedComponentFile(metadata, signatureHex, keyHex, version string) (splitManifest, error) {
	if metadata == "" || len(signatureHex) != 2*ed25519.SignatureSize || len(keyHex) != 2*ed25519.PublicKeySize {
		return splitManifest{}, errors.New("pass --components, --component-signature and the trusted --public-key")
	}
	signature, err := hex.DecodeString(signatureHex)
	if err != nil {
		return splitManifest{}, err
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		return splitManifest{}, err
	}
	raw, err := readComponentManifest(metadata)
	if err != nil {
		return splitManifest{}, err
	}
	return verifySplitManifest(raw, signature, key, version, runtime.GOOS+"-"+runtime.GOARCH)
}

func printComponentPlan(prefix, version, metadata, signatureHex, keyHex string, lines bool, out io.Writer) error {
	id, err := openSignedComponentFile(metadata, signatureHex, keyHex, version)
	if err != nil {
		return err
	}
	_, cached, err := verifiedSharedLLVM(filepath.Join(prefix, "lib", "aevix"), id.LLVM)
	if err != nil {
		return err
	}
	if lines {
		_, err := fmt.Fprintf(out, "core %s %s\nllvm %s %s %t\n", id.Core.Asset, id.Core.SHA256,
			id.LLVM.Asset, id.LLVM.SHA256, !cached)
		return err
	}
	plan := struct {
		splitManifest
		NeedLLVM bool `json:"need_llvm"`
	}{id, !cached}
	return json.NewEncoder(out).Encode(plan)
}

func installSignedComponents(action, prefix, version, core, llvm, metadata, signatureHex, keyHex string, system bool) error {
	if core == "" {
		return errors.New("pass the compiler archive with --core")
	}
	id, err := openSignedComponentFile(metadata, signatureHex, keyHex, version)
	if err != nil {
		return err
	}
	return runComponentInstall(action, prefix, core, llvm, id, system)
}

func readComponentManifest(path string) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() > 16<<10 {
		return nil, errors.New("split manifest is not a bounded regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) {
		return nil, errors.New("split manifest changed while being opened")
	}
	raw, err := io.ReadAll(io.LimitReader(f, (16<<10)+1))
	if err != nil || len(raw) > 16<<10 {
		return nil, errors.New("split manifest is too large or could not be read")
	}
	return raw, nil
}

func runComponentInstall(action, prefix, core, llvm string, id splitManifest, system bool) error {
	base := filepath.Join(prefix, "lib", "aevix")
	versions, components := filepath.Join(base, "versions"), filepath.Join(base, "components")
	for _, dir := range []string{filepath.Join(prefix, "bin"), versions, components} {
		if err := ensureDirectories(dir, system); err != nil {
			return err
		}
	}
	st, err := os.Lstat(components)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0o022 != 0 {
		return errors.New("untrusted shared component directory")
	}
	lock := filepath.Join(base, ".install-lock")
	if err := os.Mkdir(lock, 0700); err != nil {
		return fmt.Errorf("cannot acquire installation lock: %w", err)
	}
	defer os.Remove(lock)
	if err := checkLinks(prefix, base); err != nil {
		return err
	}
	dst := filepath.Join(versions, id.Version)
	if _, err := os.Lstat(dst); err == nil {
		if err := validateInstalledVersion(dst, id.Version); err != nil {
			return err
		}
		receipt, err := os.ReadFile(filepath.Join(dst, ".archive-sha256"))
		if err != nil || string(receipt) != id.FullSHA256+"\n" {
			return fmt.Errorf("Aevix %s is already installed from a different release archive", id.Version)
		}
		if tree, err := llvmTreeDigest(dst); err != nil || tree != id.LLVM.TreeSHA256 {
			return errors.New("installed LLVM tree does not match the signed release")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	} else {
		next, err := os.MkdirTemp(versions, ".components-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(next)
		if err := unpackVerifiedComponent(base, core, next, id.Core); err != nil {
			return err
		}
		shared, err := ensureSharedLLVM(base, llvm, id.LLVM)
		if err != nil {
			return err
		}
		if err := linkSharedLLVM(shared, next); err != nil {
			return err
		}
		if err := validateContents(next, id.Version); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(next, ".archive-sha256"), []byte(id.FullSHA256+"\n"), 0644); err != nil {
			return err
		}
		if err := os.Chmod(next, 0755); err != nil {
			return err
		}
		if err := os.Rename(next, dst); err != nil {
			return err
		}
	}
	if action == "stage-components" {
		fmt.Printf("Aevix %s installed from verified components without changing the default\n", id.Version)
		return nil
	}
	if err := activate(prefix, base, id.Version); err != nil {
		return err
	}
	fmt.Printf("Aevix %s and its shared LLVM are ready in %s\n", id.Version, filepath.Join(prefix, "bin"))
	return nil
}
