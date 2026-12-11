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
	"strings"
)

const cacheCLIUsage = "usage: aevix-pm cache info|path|list [--json]|clean (--key KEY|--all) [--dry-run]"

var cacheKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
var cacheVersionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]*$`)
var verifiedCacheKeyPattern = regexp.MustCompile(`^verified-.+-[a-f0-9]{64}$`)

type cacheInventoryEntry struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Layout  string `json:"layout"`
}

func cmdCache(args []string) error { return runCacheCLI(args, os.Stdout) }

func runCacheCLI(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(cacheCLIUsage)
	}
	action := args[0]
	if (action == "--help" || action == "-h" || action == "help") && len(args) == 1 {
		_, err := fmt.Fprintln(out, cacheCLIUsage)
		return err
	}
	flags := flag.NewFlagSet("cache "+action, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var jsonOut, dry, all bool
	var key string
	switch action {
	case "info", "path":
	case "list":
		flags.BoolVar(&jsonOut, "json", false, "emit JSON")
	case "clean":
		flags.BoolVar(&dry, "dry-run", false, "preview without deleting")
		flags.BoolVar(&all, "all", false, "select all recognized package entries")
		flags.StringVar(&key, "key", "", "exact key from the cache listing")
	default:
		return fmt.Errorf("unknown cache subcommand %q; %s", action, cacheCLIUsage)
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := fmt.Fprintln(out, cacheCLIUsage)
			return err
		}
		return fmt.Errorf("%w; %s", err, cacheCLIUsage)
	}
	if flags.NArg() != 0 || (action == "clean" && (all == (key != "") || (key != "" && !cacheKeyPattern.MatchString(key)))) {
		return errors.New(cacheCLIUsage)
	}
	path, err := cacheRoot()
	if err != nil {
		return err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return err
	}
	if action == "path" {
		_, err = fmt.Fprintln(out, path)
		return err
	}

	root, err := openCacheForInventory(path)
	if err != nil {
		return err
	}
	entries := []cacheInventoryEntry{}
	if root != nil {
		defer root.Close()
		entries, err = cacheInventory(root)
		if err != nil {
			return err
		}
	}
	switch action {
	case "info":
		_, err = fmt.Fprintf(out, "cache root: %s\npackages: %d\n", path, len(entries))
		return err
	case "list":
		if jsonOut {
			return json.NewEncoder(out).Encode(entries)
		}
		if len(entries) == 0 {
			_, err = fmt.Fprintln(out, "No cached packages.")
			return err
		}
		for _, e := range entries {
			if _, err = fmt.Fprintf(out, "%s %s\t%s\t%s\n", e.Name, e.Version, e.Layout, e.Key); err != nil {
				return err
			}
		}
	case "clean":
		found := false
		for _, e := range entries {
			if !all && e.Key != key {
				continue
			}
			found = true
			if dry {
				if _, err = fmt.Fprintf(out, "would remove %s\n", e.Key); err != nil {
					return err
				}
				continue
			}
			// The open root confines recursive removal to this cache. Never remove the
			// root itself, contents selected by a path, or unrelated files.
			if err = root.RemoveAll(e.Key); err != nil {
				return fmt.Errorf("clean cache key %q: %w", e.Key, err)
			}
			if _, err = fmt.Fprintf(out, "removed %s\n", e.Key); err != nil {
				return err
			}
		}
		if !found {
			if key != "" {
				return fmt.Errorf("cache key %q not found; use aevix-pm cache list", key)
			}
			_, err = fmt.Fprintln(out, "No cached packages.")
			return err
		}
	}
	return nil
}

func openCacheForInventory(path string) (*os.Root, error) {
	if filepath.Dir(path) == path {
		return nil, fmt.Errorf("refusing to use filesystem root as a package cache")
	}
	st, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("package cache is not a directory or is a symlink: %q", path)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	now, err := root.Stat(".")
	if err != nil || !os.SameFile(st, now) {
		root.Close()
		return nil, fmt.Errorf("package cache changed while opening: %q", path)
	}
	return root, nil
}

func cacheInventory(root *os.Root) ([]cacheInventoryEntry, error) {
	dir, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	entries := make([]cacheInventoryEntry, 0, len(dir))
	for _, child := range dir {
		key := child.Name()
		if !child.IsDir() || !cacheKeyPattern.MatchString(key) || strings.HasSuffix(key, ".tmp") {
			continue
		}
		manifestPath := filepath.Join(key, manifestName)
		st, err := root.Lstat(manifestPath)
		if err != nil || !st.Mode().IsRegular() || st.Size() > 256<<10 {
			continue
		}
		f, err := root.Open(manifestPath)
		if err != nil {
			continue
		}
		contents, err := io.ReadAll(io.LimitReader(f, (256<<10)+1))
		_ = f.Close()
		if err != nil || len(contents) > 256<<10 {
			continue
		}
		m := parsePackageManifest(contents)
		if !cacheKeyPattern.MatchString(m.Name) || !cacheVersionPattern.MatchString(m.Version) {
			continue
		}
		layout := "legacy"
		switch {
		case verifiedCacheKeyPattern.MatchString(key):
			layout = "content-addressed"
		case strings.Contains(key, "-sha256-") && strings.HasPrefix(key, cacheEntryName(m.Name, m.Version, "")+"-sha256-"):
			layout = "registry"
		case key == cacheEntryName(m.Name, m.Version, "") || strings.HasPrefix(key, cacheEntryName(m.Name, m.Version, "")+"-"):
		default:
			continue
		}
		entries = append(entries, cacheInventoryEntry{Key: key, Name: m.Name, Version: m.Version, Layout: layout})
	}
	return entries, nil
}
