package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const catalogAddUsage = "usage: aevix pkg add OWNER/NAME [--as ALIAS] [--version VERSION] [--allow-unverified]"

// Stamped alongside the Aevix binary; a development build needs a fixture
// release version before it can check a package's compiler requirement.
var catalogCompilerVersion = "development"

type catalogAddOptions struct {
	Qualified, Alias, Version string
	AllowUnverified           bool
}

func parseCatalogAdd(args []string) (catalogAddOptions, error) {
	out := catalogAddOptions{}
	if len(args) == 0 {
		return out, errors.New(catalogAddUsage)
	}
	out.Qualified = strings.ToLower(args[0])
	if !catalogIdentityPattern.MatchString(out.Qualified) {
		return out, errors.New(catalogAddUsage)
	}
	_, out.Alias, _ = strings.Cut(out.Qualified, "/")
	seen := map[string]bool{}
	for i := 1; i < len(args); i++ {
		flag := args[i]
		if seen[flag] {
			return out, fmt.Errorf("duplicate %s", flag)
		}
		seen[flag] = true
		switch flag {
		case "--as", "--version":
			if i+1 == len(args) || strings.HasPrefix(args[i+1], "-") {
				return out, fmt.Errorf("%s requires a value", flag)
			}
			i++
			if flag == "--as" {
				out.Alias = args[i]
			} else {
				out.Version = args[i]
			}
		case "--allow-unverified":
			out.AllowUnverified = true
		default:
			return out, fmt.Errorf("unknown option %q; %s", flag, catalogAddUsage)
		}
	}
	if !validDepName(out.Alias) || out.Alias == "std" ||
		out.Version != "" && !catalogVersionPattern.MatchString(out.Version) {
		return out, errors.New(catalogAddUsage)
	}
	return out, nil
}

func selectCatalogAdd(catalog *packageCatalog, opt catalogAddOptions, compilerVersion string) (catalogRelease, error) {
	releases, err := catalog.versions(opt.Qualified)
	if err != nil {
		return catalogRelease{}, err
	}
	for _, release := range releases {
		if opt.Version != "" && release.Version != opt.Version {
			continue
		}
		// Revoked releases are omitted from automatic selection, but an
		// explicit attempt to install one still gets its revocation error.
		if opt.Version == "" && release.Revoked {
			continue
		}
		if err := release.permitInstall(compilerVersion, opt.AllowUnverified); err != nil {
			return catalogRelease{}, err
		}
		return release, nil
	}
	return catalogRelease{}, fmt.Errorf("no matching non-revoked release for %s", opt.Qualified)
}

func cmdCatalogAdd(args []string) error {
	opt, err := parseCatalogAdd(args)
	if err != nil {
		return err
	}
	root, err := findProjectRoot()
	if err != nil {
		return err
	}
	key, err := hex.DecodeString(officialCatalogKeyHex)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("this build has no official package catalog trust key")
	}
	c := verifiedCatalogHTTP()
	catalog, err := fetchOfficialCatalog(c, key, time.Now())
	if err != nil {
		return err
	}
	release, err := selectCatalogAdd(catalog, opt, catalogCompilerVersion)
	if err != nil {
		return err
	}
	return recordCatalogAdd(root, opt, release, c, os.Stdout)
}

func recordCatalogAdd(root string, opt catalogAddOptions, release catalogRelease, client *http.Client, out io.Writer) error {
	guard := filepath.Join(root, ".aevix-catalog-add")
	if err := os.Mkdir(guard, 0700); err != nil {
		return fmt.Errorf("cannot lock catalog add in this project: %w", err)
	}
	defer os.Remove(guard)
	originalManifest, err := catalogProjectFile(filepath.Join(root, manifestName))
	if err != nil {
		return err
	}
	if originalManifest == nil {
		return errors.New("catalog add requires an existing project manifest")
	}
	originalLock, err := catalogProjectFile(filepath.Join(root, lockName))
	if err != nil {
		return err
	}
	m, err := readFrozenManifest(root)
	if err != nil {
		return err
	}
	if opt.Alias == m.Name {
		return fmt.Errorf("dependency alias %q matches the project name", opt.Alias)
	}
	if _, found := m.Deps[opt.Alias]; found {
		return fmt.Errorf("dependency alias %q already exists; choose --as or remove it first", opt.Alias)
	}
	path := filepath.ToSlash(filepath.Join("lib", opt.Alias))
	_, target, _, err := lockedInstallDestination(root, opt.Alias, path)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return fmt.Errorf("refusing to replace existing package directory %s", target)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	work, err := os.MkdirTemp(root, ".aevix-catalog-stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	source := filepath.Join(work, "source")
	if err := stageCatalogArchive(client, release, source); err != nil {
		return err
	}
	checksum, err := checksumDir(source)
	if err != nil {
		return err
	}
	pin := LockDep{
		Path: path, Version: release.Version, Source: catalogLockPrefix + release.Name,
		Rev: release.Commit, Checksum: checksum, ArchiveSHA: release.ArchiveSHA, Publisher: release.Publisher,
	}
	m.Deps[opt.Alias] = Dep{Path: path, Registry: catalogManifestPrefix + opt.Qualified, Version: release.Version}
	l, err := buildLock(root, m, func(candidate string) bool { return candidate == opt.Alias }, opt.Alias, &pin)
	if err != nil {
		return err
	}
	if err := validateFrozenLock(root, m, l); err != nil {
		return err
	}
	folders := map[string]string{opt.Alias: source}
	for name, old := range l.Dependencies {
		if name == opt.Alias {
			continue
		}
		if old.Source == "" {
			folders[name] = childPath(root, old.Path)
		} else {
			_, previous, _, err := lockedInstallDestination(root, name, old.Path)
			if err != nil {
				return err
			}
			folders[name] = previous
		}
	}
	if err := validateInstalledGraph(root, m, l, folders); err != nil {
		return err
	}
	if err := commitCatalogAdd(root, work, source, target, m, l, originalManifest, originalLock); err != nil {
		return err
	}
	if entry, err := frozenCacheDir(opt.Alias, pin); err == nil {
		_ = saveVerifiedFrozenCache(entry, target, pin.Checksum)
	}
	_, err = fmt.Fprintf(out, "Added %s@%s (%s publisher) as %s\n", release.Name, release.Version, release.Publisher, opt.Alias)
	return err
}

func commitCatalogAdd(root, work, source, target string, m *Manifest, l *Lock, originalManifest, originalLock *catalogFileSnapshot) error {
	manifest, lock := filepath.Join(root, manifestName), filepath.Join(root, lockName)
	preserve := func(path string, contents []byte, mode os.FileMode) error {
		if err := os.WriteFile(path, contents, mode.Perm()); err != nil {
			return err
		}
		return os.Chmod(path, mode.Perm())
	}
	if err := preserve(filepath.Join(work, manifestName), originalManifest.contents, originalManifest.mode); err != nil {
		return err
	}
	if err := writeManifest(work, m); err != nil {
		return err
	}
	if err := writeLock(work, l); err != nil {
		return err
	}
	lockBackup := filepath.Join(work, "previous-lock")
	if originalLock != nil {
		if err := preserve(lockBackup, originalLock.contents, originalLock.mode); err != nil {
			return err
		}
		if err := os.Chmod(filepath.Join(work, lockName), originalLock.mode.Perm()); err != nil {
			return err
		}
	}
	if !unchangedCatalogProjectFile(manifest, originalManifest) || !unchangedCatalogProjectFile(lock, originalLock) {
		return errors.New("project manifest or lock changed while adding the package")
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("package destination changed while adding it: %s", target)
	}
	if err := os.Rename(source, target); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(work, lockName), lock); err != nil {
		return errors.Join(err, os.Rename(target, source))
	}
	if err := os.Rename(filepath.Join(work, manifestName), manifest); err != nil {
		var rollback error
		if originalLock == nil {
			rollback = os.Remove(lock)
		} else {
			rollback = os.Rename(lockBackup, lock)
		}
		return errors.Join(err, rollback, os.Rename(target, source))
	}
	return nil
}

type catalogFileSnapshot struct {
	contents []byte
	mode     os.FileMode
}

func catalogProjectFile(path string) (*catalogFileSnapshot, error) {
	file, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !file.Mode().IsRegular() || file.Size() > 2<<20 {
		return nil, fmt.Errorf("expected a bounded regular project file: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !os.SameFile(file, st) {
		return nil, fmt.Errorf("project file changed while opening: %s", path)
	}
	raw, err := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 {
		return nil, fmt.Errorf("project file could not be read safely: %s", path)
	}
	return &catalogFileSnapshot{raw, file.Mode()}, nil
}

func unchangedCatalogProjectFile(path string, original *catalogFileSnapshot) bool {
	now, err := catalogProjectFile(path)
	if err != nil || original == nil || now == nil {
		return err == nil && original == nil && now == nil
	}
	return now.mode == original.mode && bytes.Equal(now.contents, original.contents)
}
