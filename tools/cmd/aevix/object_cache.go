package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// objectCacheInputs describes the compiler stages after a fresh frontend run
// and before linking. Callers must still run the linker on cache hits.
type objectCacheInputs struct {
	ProjectRoot, Source, AST, IR, Manifest        string
	Tools, ToolchainFiles, ToolchainDirs, Options []string
}

type objectCache struct {
	dir    string
	key    [sha256.Size]byte
	inputs *objectCacheInputs
}

const (
	objectCacheSchema     = "aevix-object-cache-v1"
	objectCacheEntryMagic = "AEO1"
	objectCacheHeaderSize = len(objectCacheEntryMagic) + 2*sha256.Size + 8
	objectCacheMaxObject  = 64 << 20
	objectCacheMaxInput   = 384 << 20
	objectCacheMaxInputs  = 1024 << 20
	objectCacheMaxFiles   = 4096
	objectCacheMaxEntries = 256
	objectCacheMaxBytes   = 512 << 20
)

func prepareObjectCache(inputs objectCacheInputs) (*objectCache, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil, fmt.Errorf("object caching is unsupported on %s", runtime.GOOS)
	}
	if err := checkObjectCacheLoader(); err != nil {
		return nil, err
	}
	key, err := fingerprintObjectInputs(inputs)
	if err != nil {
		return nil, err
	}
	dir, err := privateObjectCacheDir()
	if err != nil {
		return nil, err
	}
	inputs.Tools = append([]string(nil), inputs.Tools...)
	inputs.ToolchainFiles = append([]string(nil), inputs.ToolchainFiles...)
	inputs.ToolchainDirs = append([]string(nil), inputs.ToolchainDirs...)
	inputs.Options = append([]string(nil), inputs.Options...)
	return &objectCache{dir: dir, key: key, inputs: &inputs}, nil
}

func checkObjectCacheLoader() error {
	for _, binding := range os.Environ() {
		name, _, _ := strings.Cut(binding, "=")
		switch {
		case strings.HasPrefix(name, "LD_"), strings.HasPrefix(name, "DYLD_"), name == "GLIBC_TUNABLES":
			return fmt.Errorf("cannot fingerprint redirected compiler libraries")
		}
	}
	return nil
}

func objectCacheLocation() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) {
		return "", fmt.Errorf("need an absolute user cache directory")
	}
	return filepath.Join(base, "aevix", objectCacheSchema), nil
}

func privateObjectCacheDir() (string, error) {
	dir, err := objectCacheLocation()
	if err != nil {
		return "", err
	}
	base := filepath.Dir(dir)
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	// The aevix parent may already hold a package cache. Do not chmod it.
	if info, err := os.Lstat(base); err != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
		return "", fmt.Errorf("untrusted cache parent %q", base)
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return "", err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("object cache directory is not private: %q", dir)
	}
	return dir, nil
}

func fingerprintObjectInputs(inputs objectCacheInputs) ([sha256.Size]byte, error) {
	var key [sha256.Size]byte
	if !filepath.IsAbs(inputs.ProjectRoot) || !filepath.IsAbs(inputs.Source) ||
		inputs.AST == "" || inputs.Manifest == "" || len(inputs.Tools) == 0 {
		return key, fmt.Errorf("incomplete project or toolchain fingerprint")
	}

	h := sha256.New()
	for _, v := range []string{
		objectCacheSchema, runtime.GOOS, runtime.GOARCH, inputs.ProjectRoot,
		inputs.Source, fmt.Sprint(os.Getenv("AEVIX_SOS") != ""),
	} {
		writeCacheField(h, v)
	}
	writeCacheField(h, "effective compiler options")
	writeCacheField(h, fmt.Sprint(len(inputs.Options)))
	for _, v := range inputs.Options {
		writeCacheField(h, v)
	}

	total, files := int64(0), 0
	add := func(label, path string, identity bool) error {
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		before, err := os.Stat(real)
		if err != nil {
			return err
		}
		size := before.Size()
		if !before.Mode().IsRegular() || size < 0 || size > objectCacheMaxInput ||
			total+size > objectCacheMaxInputs || files == objectCacheMaxFiles {
			return fmt.Errorf("unsupported or excessive object cache input %q", path)
		}
		f, err := os.Open(real)
		if err != nil {
			return err
		}
		defer f.Close()
		start, err := f.Stat()
		if err != nil || !sameCacheFile(before, start) {
			return fmt.Errorf("object cache input changed: %q", path)
		}
		fileHash := sha256.New()
		n, err := io.Copy(fileHash, io.LimitReader(f, size+1))
		if err != nil || n != size {
			return fmt.Errorf("cannot fingerprint input %q", path)
		}
		end, err := os.Stat(real)
		if err != nil || !sameCacheFile(start, end) {
			return fmt.Errorf("object cache input changed: %q", path)
		}
		writeCacheField(h, label)
		if identity {
			writeCacheField(h, path)
			writeCacheField(h, real)
		}
		writeCacheField(h, string(fileHash.Sum(nil)))
		total += size
		files++
		return nil
	}

	// Its generated path is different every invocation. Only AST bytes matter.
	if err := add("fresh frontend AST", inputs.AST, false); err != nil {
		return key, err
	}
	if inputs.IR != "" {
		if err := add("fresh backend IR", inputs.IR, false); err != nil {
			return key, err
		}
	}
	if err := add("project manifest", inputs.Manifest, true); err != nil {
		return key, err
	}
	for _, tool := range inputs.Tools {
		p, err := exec.LookPath(tool)
		if err != nil {
			return key, err
		}
		if err := add("tool", p, true); err != nil {
			return key, err
		}
	}
	for _, path := range inputs.ToolchainFiles {
		if err := add("toolchain auxiliary file", path, true); err != nil {
			return key, err
		}
	}
	for _, dir := range inputs.ToolchainDirs {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return key, err
		}
		info, err := os.Stat(real)
		if err != nil || !info.IsDir() {
			return key, fmt.Errorf("object cache toolchain path is not a directory: %q", real)
		}
		writeCacheField(h, "toolchain libraries")
		writeCacheField(h, real)
		if err := filepath.WalkDir(real, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			return add("toolchain library", path, true)
		}); err != nil {
			return key, err
		}
	}
	copy(key[:], h.Sum(nil))
	return key, nil
}

func writeCacheField(h hash.Hash, data string) {
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(data)))
	_, _ = h.Write(n[:])
	_, _ = io.WriteString(h, data)
}

func sameCacheFile(a, b fs.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() &&
		a.Mode() == b.Mode() && a.ModTime().Equal(b.ModTime())
}

func (c *objectCache) entry() string {
	return filepath.Join(c.dir, hex.EncodeToString(c.key[:])+".obj")
}

// restore treats unverified or unavailable content exactly like a cache miss.
// It never passes a cache path to the linker or overwrites the scratch output
// unless the entire object and its content digest have been checked.
func (c *objectCache) restore(object string) bool {
	info, err := os.Lstat(c.entry())
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 ||
		info.Size() <= int64(objectCacheHeaderSize) || info.Size() > int64(objectCacheHeaderSize)+objectCacheMaxObject {
		return false
	}
	in, err := os.Open(c.entry())
	if err != nil {
		return false
	}
	defer in.Close()
	if opened, err := in.Stat(); err != nil || !sameCacheFile(info, opened) {
		return false
	}

	var header [objectCacheHeaderSize]byte
	if _, err := io.ReadFull(in, header[:]); err != nil {
		return false
	}
	pos := len(objectCacheEntryMagic)
	size := info.Size() - int64(objectCacheHeaderSize)
	if string(header[:pos]) != objectCacheEntryMagic ||
		!bytes.Equal(header[pos:pos+sha256.Size], c.key[:]) ||
		binary.BigEndian.Uint64(header[objectCacheHeaderSize-8:]) != uint64(size) {
		return false
	}
	digest := header[pos+sha256.Size : pos+2*sha256.Size]
	out, err := os.CreateTemp(filepath.Dir(object), ".aevix-object-")
	if err != nil {
		return false
	}
	defer os.Remove(out.Name())
	defer out.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(in, size+1))
	if err != nil || n != size || !bytes.Equal(h.Sum(nil), digest) || out.Close() != nil {
		return false
	}
	return os.Rename(out.Name(), object) == nil
}

// Store publishes a successful compiler result as one file. Concurrent writers
// may replace one complete entry with another; readers never see partial data.
func (c *objectCache) store(object string) error {
	if c.inputs != nil {
		key, err := fingerprintObjectInputs(*c.inputs)
		if err != nil {
			return err
		}
		if key != c.key {
			return fmt.Errorf("compiler inputs changed during object build")
		}
	}
	info, err := os.Lstat(object)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > objectCacheMaxObject {
		return fmt.Errorf("unsupported object cache payload")
	}
	if !c.roomFor(info.Size() + int64(objectCacheHeaderSize)) {
		return fmt.Errorf("object cache is full")
	}
	in, err := os.Open(object)
	if err != nil {
		return err
	}
	defer in.Close()
	if opened, err := in.Stat(); err != nil || !sameCacheFile(info, opened) {
		return fmt.Errorf("object changed before caching")
	}
	out, err := os.CreateTemp(c.dir, ".entry-")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	var header [objectCacheHeaderSize]byte
	if _, err := out.Write(header[:]); err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(in, info.Size()+1))
	if err != nil {
		return err
	}
	if current, err := in.Stat(); err != nil || n != info.Size() || !sameCacheFile(info, current) {
		return fmt.Errorf("object changed while caching")
	}
	pos := copy(header[:], objectCacheEntryMagic)
	copy(header[pos:], c.key[:])
	copy(header[pos+sha256.Size:], h.Sum(nil))
	binary.BigEndian.PutUint64(header[objectCacheHeaderSize-8:], uint64(n))
	if _, err := out.WriteAt(header[:], 0); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(out.Name(), c.entry())
}

// Once full, keep using verified hits but stop inserting new entries. The
// limits are advisory for concurrent writers; no lookup or build deletes files.
func (c *objectCache) roomFor(size int64) bool {
	dir, err := os.Open(c.dir)
	if err != nil {
		return false
	}
	defer dir.Close()
	entries, err := dir.ReadDir(objectCacheMaxEntries + 1)
	if err != nil && err != io.EOF || len(entries) > objectCacheMaxEntries {
		return false
	}
	key := filepath.Base(c.entry())
	n := 0
	for _, entry := range entries {
		if entry.Name() == key || strings.HasPrefix(entry.Name(), ".entry-") {
			continue
		}
		n++
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > objectCacheMaxBytes-size {
			return false
		}
		size += info.Size()
	}
	return n < objectCacheMaxEntries && size <= objectCacheMaxBytes
}
