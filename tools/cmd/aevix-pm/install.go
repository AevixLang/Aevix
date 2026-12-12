package main

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var gitCommitPattern = regexp.MustCompile(`^(?:[a-f0-9]{40}|[a-f0-9]{64})$`)

type installEntry struct {
	name, target, next, backup, cacheDir string
	pin                                  LockDep
	moved, placed                        bool
}

// installFrozen stages and verifies every package before replacing any of
// them. A failed download or graph validation leaves previous installs intact.
func installFrozen(root string, m *Manifest, l *Lock, offline bool) error {
	var entries []installEntry
	folders := map[string]string{}
	for _, name := range sortedLockKeys(l.Dependencies) {
		pin := l.Dependencies[name]
		if pin.Source == "" {
			folders[name] = childPath(root, pin.Path)
			continue
		}
		_, dest, vendored, err := lockedInstallDestination(root, name, pin.Path)
		if err != nil {
			return fmt.Errorf("install %s: %w", name, err)
		}
		if strings.HasPrefix(pin.Source, "git+") {
			if !gitCommitPattern.MatchString(pin.Rev) {
				return fmt.Errorf("install %s: attach a full Git commit to the lock by re-adding the package", name)
			}
			if pin.Checksum != "" && !gitTreeChecksumValid(pin.Checksum) {
				return fmt.Errorf("install %s: invalid Git tree checksum", name)
			}
		}
		if vendored {
			if qualified, fromCatalog := strings.CutPrefix(pin.Source, catalogLockPrefix); fromCatalog && !offline {
				if _, err := verifyOnlineCatalogPin(qualified, pin); err != nil {
					return fmt.Errorf("install %s: %w", name, err)
				}
			}
			if pin.Checksum == "" {
				return fmt.Errorf("install %s: vendored package lacks a verified checksum; re-add and vendor it again", name)
			}
			if err := checkInstalledChecksum(dest, pin.Checksum); err != nil {
				return fmt.Errorf("install %s: %w", name, err)
			}
			folders[name] = dest
			continue
		}
		entries = append(entries, installEntry{name: name, target: dest, pin: pin})
	}
	if len(entries) == 0 {
		return validateInstalledGraph(root, m, l, folders)
	}
	lib := filepath.Join(root, "lib")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(lib, ".aevix-locked-")
	if err != nil {
		return err
	}
	dispose := true
	defer func() {
		if dispose {
			_ = os.RemoveAll(stage)
		}
	}()

	for i := range entries {
		e := &entries[i]
		e.next = filepath.Join(stage, "next-"+e.name)
		e.backup = filepath.Join(stage, "previous-"+e.name)
		e.cacheDir, err = stageFrozenPackage(e.next, e.name, e.pin, offline)
		if err != nil {
			return fmt.Errorf("install %s: %w", e.name, err)
		}
		folders[e.name] = e.next
	}
	if err := validateInstalledGraph(root, m, l, folders); err != nil {
		return err
	}
	for i := range entries {
		e := &entries[i]
		if _, err = os.Lstat(e.target); err == nil {
			err = os.Rename(e.target, e.backup)
			e.moved = err == nil
		} else if os.IsNotExist(err) {
			err = nil
		}
		if err == nil {
			err = os.Rename(e.next, e.target)
			e.placed = err == nil
		}
		if err != nil {
			for j := i; j >= 0; j-- {
				previous := &entries[j]
				if previous.placed && os.Rename(previous.target, previous.next) != nil {
					dispose = false
					continue
				}
				if previous.moved && os.Rename(previous.backup, previous.target) != nil {
					dispose = false
				}
			}
			if !dispose {
				return fmt.Errorf("install %s: %w; recovery files left in %s", e.name, err, stage)
			}
			return fmt.Errorf("install %s: %w", e.name, err)
		}
	}
	for _, e := range entries {
		if e.cacheDir != "" {
			// Caching is optional for an online install; offline never writes a cache.
			_ = saveVerifiedFrozenCache(e.cacheDir, e.target, e.pin.Checksum)
		}
		fmt.Printf("installed %s (%s) -> lib/%s\n", e.name, e.pin.Version, e.name)
	}
	return nil
}

// Full content identity keeps package name, registry name, partial Git SHA,
// or legacy unverified cache entries from acting as authorization.
func frozenCacheDir(name string, pin LockDep) (string, error) {
	if !isSHA256Checksum(pin.Checksum) && !gitTreeChecksumValid(pin.Checksum) {
		return "", fmt.Errorf("no verifiable checksum; re-add the package with a current aevix-pm")
	}
	root, err := cacheRoot()
	if err != nil {
		return "", err
	}
	identity := pin.Checksum + "\x00" + pin.Source + "\x00" + pin.Rev
	if strings.HasPrefix(pin.Source, catalogLockPrefix) {
		identity += "\x00" + pin.ArchiveSHA + "\x00" + pin.Publisher
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
	return filepath.Join(root, "verified-"+name+"-"+key), nil
}

func saveVerifiedFrozenCache(cachePath, source, checksum string) error {
	if checkInstalledChecksum(cachePath, checksum) == nil {
		return nil
	}
	return installRegistryPackage(cachePath, checksum, func(dst string) error {
		return copyTree(source, dst)
	})
}

func stageFrozenPackage(dst, name string, pin LockDep, offline bool) (string, error) {
	qualified, fromCatalog := strings.CutPrefix(pin.Source, catalogLockPrefix)
	var lockedRelease catalogRelease
	if fromCatalog {
		if err := verifyCatalogPinIdentity(qualified, pin.Version, pin.Rev, pin.ArchiveSHA, pin.Publisher); err != nil {
			return "", err
		}
		if !offline {
			var err error
			lockedRelease, err = verifyOnlineCatalogPin(qualified, pin)
			if err != nil {
				return "", err
			}
		}
	}
	cachePath, cacheErr := frozenCacheDir(name, pin)
	if cacheErr == nil {
		if err := checkInstalledChecksum(cachePath, pin.Checksum); err == nil {
			if err := copyTree(cachePath, dst); err != nil {
				return "", err
			}
			return "", checkInstalledChecksum(dst, pin.Checksum)
		} else if offline {
			return "", fmt.Errorf("verified offline cache miss for %s@%s: %w", name, pin.Version, err)
		}
	} else if offline {
		return "", fmt.Errorf("verified offline cache unavailable for %s@%s: %w", name, pin.Version, cacheErr)
	}
	if fromCatalog {
		if err := stageCatalogArchive(verifiedCatalogHTTP(), lockedRelease, dst); err != nil {
			return "", err
		}
	} else if source, ok := strings.CutPrefix(pin.Source, "git+"); ok {
		tmp, err := os.MkdirTemp(filepath.Dir(dst), ".aevix-git-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(tmp)
		checkout := filepath.Join(tmp, "repo")
		if err := cloneGit(source, checkout, pin.Rev); err != nil {
			return "", err
		}
		if got := gitRevParse(checkout, "HEAD"); got != pin.Rev {
			return "", fmt.Errorf("Git checkout commit %q differs from pinned %q", got, pin.Rev)
		}
		if err := copyTree(checkout, dst); err != nil {
			return "", err
		}
	} else if after, ok := strings.CutPrefix(pin.Source, "registry+"); ok {
		kind, source, found := strings.Cut(after, "+")
		if !found || source == "" {
			return "", fmt.Errorf("invalid registry source")
		}
		version := pin.Rev
		if version == "" {
			version = pin.Version
		}
		if !validRegistryVersion(version) {
			return "", fmt.Errorf("invalid pinned registry version %q", version)
		}
		var err error
		switch kind {
		case "file":
			src := filepath.Join(source, name, "versions", version)
			if st, statErr := os.Stat(src); statErr != nil || !st.IsDir() {
				src = filepath.Join(source, name)
			}
			err = copyTree(src, dst)
		case "http", "https":
			err = httpFetchTarball(source, name, version, dst)
		default:
			return "", fmt.Errorf("unsupported registry scheme %q", kind)
		}
		if err != nil {
			return "", err
		}
	} else {
		return "", fmt.Errorf("unsupported package source")
	}
	if pin.Checksum == "" {
		// A legacy Git lock still pins an exact commit online. It cannot warm
		// or read a verifiable offline cache until explicitly refreshed.
		return "", nil
	}
	return cachePath, checkInstalledChecksum(dst, pin.Checksum)
}

var registryVersionPattern = regexp.MustCompile(`^[v]?[0-9]+(?:\.[0-9]+){0,2}(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

func validRegistryVersion(version string) bool {
	return registryVersionPattern.MatchString(version)
}

func gitTreeChecksumValid(checksum string) bool {
	hex, ok := strings.CutPrefix(checksum, "git-tree-sha256:")
	return ok && isSHA256Checksum("sha256:"+hex)
}

func checkInstalledChecksum(path, checksum string) error {
	if !gitTreeChecksumValid(checksum) {
		return verifyRegistryChecksum(path, checksum)
	}
	actual, err := sourceTreeChecksum(path)
	if err != nil {
		return err
	}
	if actual != checksum {
		return fmt.Errorf("checksum mismatch: expected %s, got %s", checksum, actual)
	}
	return nil
}

// Length-prefixing each path and file keeps the digest independent of the
// checkout directory without treating punctuation in the source as framing.
func sourceTreeChecksum(root string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root && !d.IsDir() {
			return fmt.Errorf("not a package directory: %s", path)
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("not a regular package file: %s", path)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(rel)))
		h.Write(length[:])
		h.Write([]byte(rel))
		binary.BigEndian.PutUint64(length[:], uint64(info.Size()))
		h.Write(length[:])
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		n, copyErr := io.Copy(h, f)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if n != info.Size() {
			return fmt.Errorf("package file changed while hashing: %s", rel)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("git-tree-sha256:%x", h.Sum(nil)), nil
}
