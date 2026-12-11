package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const compilerCacheUsage = "usage: aevix cache info|path|list [--json]|clean (--key KEY|--all) [--dry-run]"

var compilerCacheKey = regexp.MustCompile(`^[a-f0-9]{64}$`)

type compilerCacheEntry struct {
	Key   string `json:"key"`
	Bytes int64  `json:"bytes"`
	info  fs.FileInfo
}

func runCompilerCache(args []string, out io.Writer, location func() (string, error)) error {
	if len(args) == 0 {
		return errors.New(compilerCacheUsage)
	}
	action := args[0]
	if (action == "--help" || action == "-h" || action == "help") && len(args) == 1 {
		_, err := fmt.Fprintln(out, compilerCacheUsage)
		return err
	}
	flags := flag.NewFlagSet("cache "+action, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var jsonOut, dryRun, all bool
	var key string
	switch action {
	case "info", "path":
	case "list":
		flags.BoolVar(&jsonOut, "json", false, "show cache entries as JSON")
	case "clean":
		flags.BoolVar(&dryRun, "dry-run", false, "preview without deleting")
		flags.BoolVar(&all, "all", false, "remove all recognized compiled objects")
		flags.StringVar(&key, "key", "", "exact key from the cache listing")
	default:
		return fmt.Errorf("unknown cache command %q; %s", action, compilerCacheUsage)
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := fmt.Fprintln(out, compilerCacheUsage)
			return err
		}
		return err
	}
	if flags.NArg() != 0 || action == "clean" && (all == (key != "") || key != "" && !compilerCacheKey.MatchString(key)) {
		return errors.New(compilerCacheUsage)
	}
	path, err := location()
	if err != nil {
		return err
	}
	if action == "path" {
		_, err := fmt.Fprintln(out, path)
		return err
	}
	root, err := openCompilerCache(path)
	if err != nil {
		return err
	}
	entries := []compilerCacheEntry{}
	if root != nil {
		defer root.Close()
		entries, err = compilerCacheInventory(root)
		if err != nil {
			return err
		}
	}
	if action == "info" {
		var bytes int64
		for _, e := range entries {
			bytes += e.Bytes
		}
		_, err := fmt.Fprintf(out, "compiler cache root: %s\nobjects: %d\nbytes: %d\n", path, len(entries), bytes)
		return err
	}
	if jsonOut {
		return json.NewEncoder(out).Encode(entries)
	}
	if len(entries) == 0 && key == "" {
		_, err := fmt.Fprintln(out, "No cached compiler objects.")
		return err
	}
	found := false
	for _, e := range entries {
		if key != "" && e.Key != key {
			continue
		}
		found = true
		if action == "list" {
			_, err = fmt.Fprintf(out, "%s\t%d bytes\n", e.Key, e.Bytes)
		} else if dryRun {
			_, err = fmt.Fprintf(out, "would remove %s\t%d bytes\n", e.Key, e.Bytes)
		} else {
			name := e.Key + ".obj"
			st, statErr := root.Lstat(name)
			if statErr != nil || !sameCacheFile(e.info, st) {
				return fmt.Errorf("compiler cache entry %q changed since inspection; retry", e.Key)
			}
			if err = root.Remove(name); err != nil {
				return fmt.Errorf("remove compiler cache key %q: %w", e.Key, err)
			}
			_, err = fmt.Fprintf(out, "removed %s\t%d bytes\n", e.Key, e.Bytes)
		}
		if err != nil {
			return err
		}
	}
	if !found && key != "" {
		return fmt.Errorf("compiler cache key %q not found; use aevix cache list", key)
	}
	return nil
}

func openCompilerCache(path string) (*os.Root, error) {
	if !filepath.IsAbs(path) || filepath.Base(path) != objectCacheSchema || filepath.Base(filepath.Dir(path)) != "aevix" {
		return nil, errors.New("invalid compiler cache location")
	}
	parent, err := os.Lstat(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !parent.IsDir() || parent.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("untrusted compiler cache parent %q", filepath.Dir(path))
	}
	dir, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !dir.IsDir() || dir.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("compiler cache directory is not private: %q", path)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	if opened, err := root.Stat("."); err != nil || !os.SameFile(dir, opened) {
		root.Close()
		return nil, fmt.Errorf("compiler cache changed while opening: %q", path)
	}
	return root, nil
}

func compilerCacheInventory(root *os.Root) ([]compilerCacheEntry, error) {
	const maxInventory = 4096
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.ReadDir(maxInventory + 1)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(names) > maxInventory {
		return nil, errors.New("compiler cache contains too many files to inspect safely")
	}
	entries := make([]compilerCacheEntry, 0)
	for _, entry := range names {
		key, suffix := strings.CutSuffix(entry.Name(), ".obj")
		if !suffix || !compilerCacheKey.MatchString(key) {
			continue
		}
		st, err := root.Lstat(entry.Name())
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if st.Mode().IsRegular() && st.Mode().Perm()&0o077 == 0 && st.Size() <= int64(objectCacheMaxObject+objectCacheHeaderSize) {
			entries = append(entries, compilerCacheEntry{key, st.Size(), st})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })
	return entries, nil
}
