// aevix-install manages verified native Aevix bundles under a single prefix.
package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var commands = []string{"aevix", "aevix-pm", "aevix-family"}
var validVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$`)

const maxArchive int64 = 2 << 30
const maxExtract int64 = 4 << 30

type manifest struct {
	Schema  int    `json:"schema"`
	Version string `json:"version"`
	Target  string `json:"target"`
}

func main() {
	if len(os.Args) < 2 {
		fail(errors.New("usage: aevix-install install|stage|install-components|stage-components|component-plan|switch|uninstall [flags]"))
	}
	action := os.Args[1]
	f := flag.NewFlagSet(action, flag.ExitOnError)
	system := f.Bool("system", false, "install for every user (requires root)")
	prefix := f.String("prefix", "", "target prefix (defaults to ~/.local, or /usr/local in system mode)")
	version := f.String("version", "", "exact version (required for install and switch)")
	expected := f.String("expect-current", "", "switch only if the installed default is this exact version")
	archive := f.String("archive", "", "path to a locally downloaded release archive")
	digest := f.String("sha256", "", "archive SHA-256 from trusted release metadata")
	publicKey := f.String("public-key", "", "independently obtained Ed25519 release key, hex")
	signature := f.String("signature", "", "Ed25519 signature of the exact release, hex")
	coreArchive := f.String("core", "", "a signed split package's compiler archive")
	llvmArchive := f.String("llvm", "", "a signed split package's LLVM archive, if not already cached")
	components := f.String("components", "", "signed split component manifest JSON")
	componentSignature := f.String("component-signature", "", "Ed25519 signature of the split manifest, hex")
	planLines := f.Bool("plan-lines", false, "show the signed download plan in shell-friendly lines")
	_ = f.Parse(os.Args[2:])
	if f.NArg() != 0 {
		fail(errors.New("unexpected arguments"))
	}
	if *system != (os.Geteuid() == 0) && action != "component-plan" {
		fail(errors.New("use --system only as root; do not use sudo for a personal installation"))
	}
	if *prefix == "" {
		if *system {
			*prefix = "/usr/local"
		} else {
			home, err := os.UserHomeDir()
			if err != nil {
				fail(err)
			}
			*prefix = filepath.Join(home, ".local")
		}
	}
	if !filepath.IsAbs(*prefix) || filepath.Clean(*prefix) == "/" {
		fail(errors.New("prefix must be an absolute path other than /"))
	}
	if action == "component-plan" {
		if *archive != "" || *digest != "" || *signature != "" || *expected != "" || *coreArchive != "" || *llvmArchive != "" {
			fail(errors.New("component-plan accepts signed metadata only"))
		}
		if err := printComponentPlan(filepath.Clean(*prefix), *version, *components,
			*componentSignature, *publicKey, *planLines, os.Stdout); err != nil {
			fail(err)
		}
		return
	}
	if *planLines {
		fail(errors.New("--plan-lines requires component-plan"))
	}
	if action == "install-components" || action == "stage-components" {
		if *archive != "" || *digest != "" || *signature != "" || *expected != "" {
			fail(errors.New("split installation uses --components, --component-signature and --core"))
		}
		if err := installSignedComponents(action, filepath.Clean(*prefix), *version, *coreArchive, *llvmArchive,
			*components, *componentSignature, *publicKey, *system); err != nil {
			fail(err)
		}
		return
	}
	if *coreArchive != "" || *llvmArchive != "" || *components != "" || *componentSignature != "" {
		fail(errors.New("split options require install-components or stage-components"))
	}
	addsArchive := action == "install" || action == "stage"
	if !addsArchive && action != "switch" && action != "uninstall" {
		fail(errors.New("unknown action"))
	}
	if action != "uninstall" && !validVersion.MatchString(*version) {
		fail(errors.New("pass an exact Aevix version"))
	}
	if *expected != "" && (action != "switch" || !validVersion.MatchString(*expected)) {
		fail(errors.New("--expect-current requires switch and an exact version"))
	}
	if !addsArchive && (*archive != "" || *digest != "" || *publicKey != "" || *signature != "") {
		fail(errors.New("archive and SHA-256 are only accepted by install and stage"))
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		fail(errors.New("installer supports macOS and Linux"))
	}
	if *publicKey != "" || *signature != "" {
		if err := verifySignature(*version, *digest, *publicKey, *signature); err != nil {
			fail(err)
		}
	}
	if err := runConditional(action, filepath.Clean(*prefix), *version, *archive, *digest, *system, *expected); err != nil {
		fail(err)
	}
}

func releaseIdentity(version, digest string) string {
	return "aevix-release-v1\n" + runtime.GOOS + "-" + runtime.GOARCH + "\n" + version + "\n" + strings.ToLower(digest) + "\n"
}

func verifySignature(version, digest, key, sig string) error {
	pub, err := hex.DecodeString(key)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("invalid Ed25519 public key")
	}
	signature, err := hex.DecodeString(sig)
	if err != nil || len(signature) != ed25519.SignatureSize {
		return errors.New("invalid Ed25519 signature")
	}
	if _, err := hex.DecodeString(digest); err != nil || len(digest) != 64 {
		return errors.New("invalid signed SHA-256")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), []byte(releaseIdentity(version, digest)), signature) {
		return errors.New("release signature does not match the requested target, version or SHA-256")
	}
	return nil
}

func fail(err error) { fmt.Fprintln(os.Stderr, "aevix-install:", err); os.Exit(1) }

func run(action, prefix, version, archive, digest string, system bool) error {
	return runConditional(action, prefix, version, archive, digest, system, "")
}

func runConditional(action, prefix, version, archive, digest string, system bool, expected string) error {
	bin := filepath.Join(prefix, "bin")
	base := filepath.Join(prefix, "lib", "aevix")
	versions := filepath.Join(base, "versions")
	if action == "uninstall" {
		if _, err := os.Lstat(base); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
	}
	for _, dir := range []string{bin, versions} {
		if err := ensureDirectories(dir, system); err != nil {
			return err
		}
	}
	lock := filepath.Join(base, ".install-lock")
	if err := os.Mkdir(lock, 0700); err != nil {
		return fmt.Errorf("cannot acquire %s (another install may be active): %w", lock, err)
	}
	defer os.Remove(lock)
	if err := checkLinks(prefix, base); err != nil {
		return err
	}
	if expected != "" {
		current, err := os.Readlink(filepath.Join(base, "current"))
		if err != nil || current != filepath.Join("versions", expected) {
			return fmt.Errorf("default changed while preparing activation (expected %s); select again", expected)
		}
	}
	if action == "uninstall" {
		for _, name := range commands {
			if err := os.Remove(filepath.Join(bin, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		if err := os.Remove(filepath.Join(base, "current")); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		fmt.Println("Aevix commands removed; version archives remain in", versions)
		return nil
	}
	dest := filepath.Join(versions, version)
	if action == "install" || action == "stage" {
		if err := installArchive(base, dest, archive, digest, version); err != nil {
			return err
		}
	} else {
		if err := validateInstalledVersion(dest, version); err != nil {
			return err
		}
	}
	if action == "stage" {
		fmt.Printf("Aevix %s installed without changing the default\n", version)
		return nil
	}
	if err := activate(prefix, base, version); err != nil {
		return err
	}
	fmt.Printf("Aevix %s available in %s (select this directory in PATH if needed)\n", version, bin)
	return nil
}

// Reject symlink ancestors, and in system mode never place root-owned files
// inside an ancestor writable by an untrusted account.
func ensureDirectories(dir string, system bool) error {
	parent := filepath.Dir(dir)
	if parent != dir {
		if err := ensureDirectories(parent, system); err != nil {
			return err
		}
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) && parent != dir {
		if err := os.Mkdir(dir, 0755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("refusing non-directory or symlink %s", dir)
	}
	if system && !trustedRootOwner(info) {
		return fmt.Errorf("refusing untrusted system directory %s", dir)
	}
	return nil
}

func checkLinks(prefix, base string) error {
	for _, name := range commands {
		p := filepath.Join(prefix, "bin", name)
		target, err := os.Readlink(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || target != commandLink(name) && (name != "aevix" || target != launcherLink()) {
			return fmt.Errorf("refusing to overwrite unrelated command %s", p)
		}
		if name == "aevix" && target == launcherLink() {
			ok, err := existingLauncher(base)
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("managed Aevix command points to a missing launcher")
			}
		}
	}
	p := filepath.Join(base, "current")
	target, err := os.Readlink(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || filepath.Dir(target) != "versions" || !validVersion.MatchString(filepath.Base(target)) {
		return fmt.Errorf("refusing non-Aevix active version %s", p)
	}
	if err := validateInstalledVersion(filepath.Join(base, target), filepath.Base(target)); err != nil {
		return err
	}
	return nil
}

func commandLink(name string) string {
	return filepath.Join("..", "lib", "aevix", "current", "bin", name)
}

func launcherLink() string {
	return filepath.Join("..", "lib", "aevix", "launcher")
}

func existingLauncher(base string) (bool, error) {
	return existingManagedTool(base, "launcher")
}

func existingManagedTool(base, name string) (bool, error) {
	file := filepath.Join(base, name)
	st, err := os.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 || !trustedLauncherOwner(st) {
		return false, fmt.Errorf("refusing invalid managed executable %s", file)
	}
	return true, nil
}

func trustedLauncherOwner(st fs.FileInfo) bool {
	// System mode already checks the enclosing directory chain.
	return os.Geteuid() != 0 || trustedRootOwner(st)
}

func ensureLauncher(base, version string) (bool, error) {
	return ensureManagedTool(base, version, "aevix-toolchain", "launcher")
}

func ensureManagedTool(base, version, bundled, managed string) (bool, error) {
	if ok, err := existingManagedTool(base, managed); ok || err != nil {
		return ok, err
	}
	bundle := filepath.Join(base, "versions", version, "bin", bundled)
	st, err := os.Lstat(bundle)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // A pre-launcher full bundle.
	}
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 || st.Size() <= 0 || st.Size() > 32<<20 {
		return false, fmt.Errorf("invalid %s in the bundle", bundled)
	}
	src, err := os.Open(bundle)
	if err != nil {
		return false, err
	}
	defer src.Close()
	snapshot, err := src.Stat()
	if err != nil || !os.SameFile(st, snapshot) {
		return false, fmt.Errorf("bundled %s changed while opening", bundled)
	}
	f, err := os.CreateTemp(base, ".managed-tool-")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	n, copyErr := io.Copy(f, io.LimitReader(src, st.Size()+1))
	modeErr := f.Chmod(0755)
	closeErr := f.Close()
	if err := errors.Join(copyErr, modeErr, closeErr); err != nil {
		return false, err
	}
	if n != st.Size() {
		return false, fmt.Errorf("bundled %s changed while copying", bundled)
	}
	// A hard-link publishes the immutable local copy without replacing anything.
	if err := os.Link(f.Name(), filepath.Join(base, managed)); err != nil {
		return false, err
	}
	return true, nil
}

func activate(prefix, base, version string) error {
	stable, err := ensureLauncher(base, version)
	if err != nil {
		return err
	}
	if stable {
		if _, err := ensureManagedTool(base, version, "aevix-install", "installer"); err != nil {
			return err
		}
	}
	var created []string
	keep := false
	defer func() {
		if !keep {
			for _, name := range created {
				_ = os.Remove(name)
			}
		}
	}()
	for _, name := range commands {
		p := filepath.Join(prefix, "bin", name)
		target := commandLink(name)
		if name == "aevix" && stable {
			target = launcherLink()
		}
		current, err := os.Readlink(p)
		if err == nil {
			if current != target {
				if name != "aevix" || current != commandLink(name) || !stable {
					return fmt.Errorf("command link changed during installation: %s", p)
				}
				if err := migrateCommandLink(p, target); err != nil {
					return err
				}
			}
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.Symlink(target, p); err != nil {
			return err
		}
		created = append(created, p)
	}
	tmp, err := os.MkdirTemp(base, ".activate-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	link := filepath.Join(tmp, "current")
	if err := os.Symlink(filepath.Join("versions", version), link); err != nil {
		return err
	}
	if err := os.Rename(link, filepath.Join(base, "current")); err != nil {
		return err
	}
	keep = true
	return nil
}

func migrateCommandLink(command, target string) error {
	dir, err := os.MkdirTemp(filepath.Dir(command), ".aevix-launcher-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	next := filepath.Join(dir, "aevix")
	if err := os.Symlink(target, next); err != nil {
		return err
	}
	return os.Rename(next, command)
}

func installArchive(base, dest, archive, digest, version string) error {
	if archive == "" || len(digest) != 64 {
		return errors.New("pass --archive and trusted --sha256")
	}
	sha, err := hex.DecodeString(digest)
	if err != nil {
		return errors.New("invalid --sha256")
	}
	digest = hex.EncodeToString(sha)
	dir, err := os.MkdirTemp(base, ".install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	verified, err := os.OpenFile(filepath.Join(dir, "archive"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer verified.Close()
	src, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("archive must be a regular file")
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(verified, h), io.LimitReader(src, maxArchive+1))
	if err != nil {
		return err
	}
	if n > maxArchive || hex.EncodeToString(h.Sum(nil)) != digest {
		return errors.New("archive does not match the expected SHA-256 or exceeds the size limit")
	}
	if _, err := os.Lstat(dest); err == nil {
		if err := validateInstalledVersion(dest, version); err != nil {
			return err
		}
		old, err := os.ReadFile(filepath.Join(dest, ".archive-sha256"))
		if err != nil {
			return err
		}
		if string(old) != digest+"\n" {
			return fmt.Errorf("version %s already exists with different release contents", version)
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	stage := filepath.Join(dir, "version")
	if err := os.Mkdir(stage, 0755); err != nil {
		return err
	}
	if _, err := verified.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := extract(verified, stage); err != nil {
		return err
	}
	if err := validateContents(stage, version); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, ".archive-sha256"), []byte(digest+"\n"), 0644); err != nil {
		return err
	}
	return os.Rename(stage, dest)
}

func extract(input io.Reader, dest string) error {
	gzipReader, err := gzip.NewReader(input)
	if err != nil {
		return err
	}
	defer gzipReader.Close()
	r := tar.NewReader(gzipReader)
	total := int64(0)
	seen := map[string]bool{}
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(h.Name, "/")
		first, _, _ := strings.Cut(name, "/")
		if path.Clean(name) != name || strings.ContainsAny(name, "\\\x00") ||
			(first != "bin" && first != "libexec" && first != "share") ||
			seen[name] || len(seen) >= 25000 {
			return fmt.Errorf("unsafe or duplicate archive entry %q", name)
		}
		seen[name] = true
		p := filepath.Join(dest, filepath.FromSlash(name))
		if h.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(p, 0755); err != nil {
				return err
			}
			continue
		}
		if h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > maxExtract-total {
			return fmt.Errorf("unsupported or oversized archive entry %q", name)
		}
		total += h.Size
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			return err
		}
		mode := fs.FileMode(0644)
		if h.Mode&0111 != 0 {
			mode = 0755
		}
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		_, copyErr := io.CopyN(f, r, h.Size)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func validateInstalledVersion(dest, version string) error {
	fi, err := os.Lstat(dest)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("not an installed Aevix directory: %s", dest)
	}
	if fi, err := os.Lstat(filepath.Join(dest, ".archive-sha256")); err != nil || !fi.Mode().IsRegular() || fi.Size() != 65 {
		return fmt.Errorf("missing or invalid install receipt in %s", dest)
	}
	return validateContents(dest, version)
}

func validateContents(dest, version string) error {
	mpath := filepath.Join(dest, "share", "aevix", "install.json")
	fi, err := os.Lstat(mpath)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() > 4096 {
		return errors.New("invalid bundle manifest")
	}
	b, err := os.ReadFile(mpath)
	if err != nil {
		return err
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	if m.Schema != 1 || m.Version != version || m.Target != runtime.GOOS+"-"+runtime.GOARCH {
		return fmt.Errorf("bundle target/version mismatch (got %s %s)", m.Target, m.Version)
	}
	for _, name := range commands {
		p := filepath.Join(dest, "bin", name)
		if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0111 == 0 {
			return fmt.Errorf("missing executable %s", name)
		}
	}
	return nil
}
