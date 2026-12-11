// ============================================================================
// aevix-pm: the Aevix package manager.
//
// This is the "smart" half of the package-management contract. The compiler
// (both frontends) is deliberately dumb and read-only: it consumes aevix.lock
// to resolve `pkg:module` imports. aevix-pm is the only writer of aevix.toml
// (human intent) and aevix.lock (pinned, resolved graph).
//
// The whole tool is self-contained on purpose. It depends only on the Go
// standard library and never imports compiler code, so it can be lifted out
// into a standalone repository without touching the compiler. See
// notes/package-manager.md for the full contract.
// ============================================================================
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Manifest mirrors aevix.toml: the declared intent a human edits. It is kept
// minimal on purpose — a package name, a version, and a set of dependencies.
type Manifest struct {
	Name    string
	Version string
	Deps    map[string]Dep
}

// Dep is one declared dependency: either a local working tree (Path) or a
// remote git repository (Git), plus an optional semver range and an optional
// exact revision. The two sources are mutually exclusive.
type Dep struct {
	Path     string // directory of the package, relative to the manifest
	Git      string // remote git URL (https://, ssh://, or file://)
	Registry string // registry path or URL (source=registry+...)
	Rev      string // optional exact tag/commit; empty means "newest tag in range"
	Version  string // semver range, or the detected version for path deps
}

// Lock mirrors aevix.lock: the resolved, reproducible graph the compiler reads.
// It is JSON to match the format both frontends already parse today.
type Lock struct {
	Name         string             `json:"name"`
	Version      string             `json:"version"`
	ManifestHash string             `json:"manifest_hash,omitempty"`
	Dependencies map[string]LockDep `json:"dependencies"`
}

// LockDep is one pinned dependency in the lock. Path is always the materialized
// directory the compiler reads; Source/Rev are provenance for remote deps.
type LockDep struct {
	Version      string `json:"version,omitempty"`        // pinned version
	Path         string `json:"path,omitempty"`           // materialized dir relative to project
	Source       string `json:"source,omitempty"`         // git+..., registry+file+..., registry+http+...
	Rev          string `json:"rev,omitempty"`            // pinned commit/tag
	Checksum     string `json:"checksum,omitempty"`       // sha256:... content digest
	ArchiveSHA   string `json:"archive_sha256,omitempty"` // signed original source archive
	Publisher    string `json:"publisher,omitempty"`      // recorded catalog designation
	RequestedRev string `json:"requested_rev,omitempty"`  // explicit Git revision in the manifest
}

const manifestName = "aevix.toml"
const lockName = "aevix.lock"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "--help", "-h", "help":
		usage()
	case "init":
		run(cmdInit(os.Args[2:]))
	case "add":
		run(cmdAdd(os.Args[2:]))
	case "remove", "rm":
		run(cmdRemove(os.Args[2:]))
	case "list":
		run(cmdList(os.Args[2:]))
	case "install":
		run(cmdInstall(os.Args[2:]))
	case "cache":
		run(cmdCache(os.Args[2:]))
	case "search":
		run(cmdCatalogSearch(os.Args[2:]))
	case "pack":
		run(cmdPack(os.Args[2:]))
	case "publish":
		run(cmdPublish(os.Args[2:]))
	case "serve":
		run(cmdServe(os.Args[2:]))
	case "vendor":
		run(cmdVendor(os.Args[2:]))
	case "update":
		run(cmdUpdate(os.Args[2:]))
	case "tree":
		run(cmdTree(os.Args[2:]))
	case "why":
		run(cmdWhy(os.Args[2:]))
	default:
		fmt.Fprintf(os.Stderr, "aevix-pm: unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

// run prints a command error and exits non-zero; nil is a clean success.
func run(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "aevix-pm:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage: aevix-pm <command> [arguments]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "Commands:")
	fmt.Fprintln(os.Stderr, "  init [name]              Create aevix.toml and an empty aevix.lock")
	fmt.Fprintln(os.Stderr, "  add <name> --path <dir>  Add a local path dependency and update the lock")
	fmt.Fprintln(os.Stderr, "  add <name> --git <url>   Add a git dependency, newest tag in range")
	fmt.Fprintln(os.Stderr, "  remove <name>            Remove a dependency and update the lock")
	fmt.Fprintln(os.Stderr, "  update [name] [--dry-run] Re-resolve deps or preview without changing the project")
	fmt.Fprintln(os.Stderr, "  list                     List declared dependencies")
	fmt.Fprintln(os.Stderr, "  install [--locked] [--offline]  Materialize dependencies pinned in aevix.lock")
	fmt.Fprintln(os.Stderr, "  vendor                   Copy dependencies into lib/vendor/")
	fmt.Fprintln(os.Stderr, "  search OWNER/NAME        Read release and publisher information from the signed catalog")
	fmt.Fprintln(os.Stderr, "  pack [--out FILE]        Create a reproducible source asset without publishing")
	fmt.Fprintln(os.Stderr, "  publish [--registry <dir>]  Pack + index to a directory registry")
	fmt.Fprintln(os.Stderr, "  cache <command>          Inspect or explicitly clean cached package downloads")
	fmt.Fprintln(os.Stderr, "  tree                     Print the resolved dependency graph")
	fmt.Fprintln(os.Stderr, "  why <name>               Explain why a package is in the graph")
}

// findProjectRoot walks up from the current directory looking for a manifest or
// a lock, mirroring the compiler's own project-root detection so both tools
// agree on where a project begins.
func findProjectRoot() (string, error) {
	d, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if fileExists(filepath.Join(d, manifestName)) || fileExists(filepath.Join(d, lockName)) {
			return d, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", fmt.Errorf("not inside an aevix project (no %s found)", manifestName)
		}
		d = parent
	}
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// manifestSyntax strips an inline comment without interpreting quoted values.
func manifestSyntax(raw string) string {
	var quote rune
	escaped := false
	for i, r := range raw {
		if quote != 0 {
			if escaped {
				escaped = false
			} else if quote == '"' && r == '\\' {
				escaped = true
			} else if r == quote {
				quote = 0
			}
			continue
		}
		if r == '"' || r == '\'' {
			quote = r
		} else if r == '#' {
			return strings.TrimSpace(raw[:i])
		}
	}
	return strings.TrimSpace(raw)
}

func manifestSection(line string) (string, bool) {
	if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
		return strings.TrimSpace(line[1 : len(line)-1]), true
	}
	return "", false
}

func dependencyLine(name string, d Dep) string {
	var parts []string
	if d.Path != "" {
		parts = append(parts, fmt.Sprintf("path = %s", quote(d.Path)))
	}
	if d.Git != "" {
		parts = append(parts, fmt.Sprintf("git = %s", quote(d.Git)))
	}
	if d.Registry != "" {
		parts = append(parts, fmt.Sprintf("registry = %s", quote(d.Registry)))
	}
	if d.Version != "" {
		parts = append(parts, fmt.Sprintf("version = %s", quote(d.Version)))
	}
	if d.Rev != "" {
		parts = append(parts, fmt.Sprintf("rev = %s", quote(d.Rev)))
	}
	return fmt.Sprintf("%s = { %s }", name, strings.Join(parts, ", "))
}

// writeManifest only updates the dependency rows owned by aevix-pm. Project
// settings, comments, other tables, and unchanged dependency rows are kept
// verbatim, rather than round-tripped through the package manager's TOML subset.
func writeManifest(root string, m *Manifest) error {
	path := filepath.Join(root, manifestName)
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	eol := "\n"
	if strings.Contains(string(data), "\r\n") {
		eol = "\r\n"
	}
	var out strings.Builder
	seen := map[string]bool{}
	flush := func() {
		for _, name := range sortedKeys(m.Deps) {
			if !seen[name] {
				if out.Len() != 0 && !strings.HasSuffix(out.String(), "\n") {
					out.WriteString(eol)
				}
				out.WriteString(dependencyLine(name, m.Deps[name]) + eol)
				seen[name] = true
			}
		}
	}
	if os.IsNotExist(err) {
		fmt.Fprintf(&out, "[package]%sname = %s%sversion = %s%s%s[dependencies]%s",
			eol, quote(m.Name), eol, quote(m.Version), eol, eol, eol)
		flush()
		return os.WriteFile(path, []byte(out.String()), 0o644)
	}
	haveDependencies := false
	inDependencies := false
	for _, raw := range strings.SplitAfter(string(data), "\n") {
		syntax := manifestSyntax(raw)
		if section, ok := manifestSection(syntax); ok {
			if inDependencies {
				flush()
			}
			inDependencies = section == "dependencies"
			if inDependencies {
				if haveDependencies {
					return fmt.Errorf("duplicate [dependencies] in %s", manifestName)
				}
				haveDependencies = true
			}
			out.WriteString(raw)
			continue
		}
		if inDependencies {
			key, value, found := cut(syntax, "=")
			key = strings.TrimSpace(key)
			previous, known := parseInlineTable(strings.TrimSpace(value))
			next, retain := m.Deps[key]
			if found && !known && retain {
				return fmt.Errorf("unable to edit unsupported dependency declaration for %q", key)
			}
			if found && known {
				if retain {
					if previous == next {
						out.WriteString(raw)
					} else {
						out.WriteString(dependencyLine(key, next) + eol)
					}
					seen[key] = true
				}
				continue
			}
		}
		out.WriteString(raw)
	}
	if !haveDependencies {
		if out.Len() != 0 {
			if !strings.HasSuffix(out.String(), "\n") {
				out.WriteString(eol)
			}
			out.WriteString(eol)
		}
		out.WriteString("[dependencies]" + eol)
	}
	flush()
	return os.WriteFile(path, []byte(out.String()), 0o644)
}

// writeLock emits aevix.lock as indented JSON with sorted dependency keys, so
// the compiler sees a stable file and diffs stay minimal.
func writeLock(root string, l *Lock) error {
	if l.Dependencies == nil {
		l.Dependencies = map[string]LockDep{}
	}
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, lockName), append(data, '\n'), 0o644)
}

func readLock(root string) (*Lock, error) {
	data, err := os.ReadFile(filepath.Join(root, lockName))
	if err != nil {
		return nil, err
	}
	var l Lock
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, fmt.Errorf("cannot parse %s: %w", lockName, err)
	}
	if l.Dependencies == nil {
		l.Dependencies = map[string]LockDep{}
	}
	return &l, nil
}

// readManifest parses the small TOML subset writeManifest emits. It is a
// focused line-based reader rather than a general TOML library so the tool
// stays dependency-free and easy to extract.
func readManifest(root string) (*Manifest, error) {
	data, err := os.ReadFile(filepath.Join(root, manifestName))
	if err != nil {
		return nil, err
	}
	return parsePackageManifest(data), nil
}

func parsePackageManifest(data []byte) *Manifest {
	m := &Manifest{Deps: map[string]Dep{}}
	section := ""
	for _, raw := range strings.Split(string(data), "\n") {
		line := manifestSyntax(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if name, ok := manifestSection(line); ok {
			section = name
			continue
		}
		key, val, ok := cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch section {
		case "package":
			switch key {
			case "name":
				m.Name = unquote(val)
			case "version":
				m.Version = unquote(val)
			}
		case "dependencies":
			if dep, ok := parseInlineTable(val); ok {
				m.Deps[key] = dep
			}
		}
	}
	return m
}

// parseInlineTable reads `{ path = "...", version = "..." }` into a Dep.
func parseInlineTable(val string) (Dep, bool) {
	val = strings.TrimSpace(val)
	if !strings.HasPrefix(val, "{") || !strings.HasSuffix(val, "}") {
		return Dep{}, false
	}
	inner := strings.TrimSpace(val[1 : len(val)-1])
	var d Dep
	for _, part := range splitTop(inner, ',') {
		k, v, ok := cut(part, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "path":
			d.Path = unquote(v)
		case "git":
			d.Git = unquote(v)
		case "registry":
			d.Registry = unquote(v)
		case "version":
			d.Version = unquote(v)
		case "rev":
			d.Rev = unquote(v)
		}
	}
	if d.Path == "" && d.Git == "" {
		return Dep{}, false
	}
	return d, true
}

func cmdInit(args []string) error {
	name := ""
	if len(args) > 0 {
		name = args[0]
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	if name == "" {
		name = filepath.Base(root)
	}
	if fileExists(filepath.Join(root, manifestName)) {
		return fmt.Errorf("%s already exists", manifestName)
	}
	m := &Manifest{Name: name, Version: "0.1.0", Deps: map[string]Dep{}}
	if err := writeManifest(root, m); err != nil {
		return err
	}
	l := &Lock{Name: name, Version: "0.1.0", Dependencies: map[string]LockDep{}}
	if err := writeLock(root, l); err != nil {
		return err
	}
	fmt.Printf("Initialized package %q\n", name)
	return nil
}

func cmdAdd(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: aevix-pm add <name> (--path <dir> | --git <url>) [--version <range>] [--rev <rev>]")
	}
	if strings.Contains(args[0], "/") {
		return cmdCatalogAdd(args)
	}
	name := args[0]
	if !validDepName(name) {
		return fmt.Errorf("invalid package name %q (use [a-z0-9_-])", name)
	}
	var path, gitURL, registry, version, rev string
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--path":
			if i+1 >= len(args) {
				return fmt.Errorf("--path requires a directory")
			}
			path = args[i+1]
			i++
		case "--git":
			if i+1 >= len(args) {
				return fmt.Errorf("--git requires a URL")
			}
			gitURL = args[i+1]
			i++
		case "--registry":
			if i+1 >= len(args) {
				return fmt.Errorf("--registry requires a path")
			}
			registry = args[i+1]
			i++
		case "--version":
			if i+1 >= len(args) {
				return fmt.Errorf("--version requires a value")
			}
			version = args[i+1]
			if !validRange(version) {
				return fmt.Errorf("invalid version range: %s", version)
			}
			i++
		case "--rev":
			if i+1 >= len(args) {
				return fmt.Errorf("--rev requires a tag or commit")
			}
			rev = args[i+1]
			i++
		default:
			return fmt.Errorf("unexpected argument %q", args[i])
		}
	}
	if path == "" && gitURL == "" && registry == "" {
		return fmt.Errorf("add requires --path, --git, or --registry")
	}
	count := 0
	if path != "" {
		count++
	}
	if gitURL != "" {
		count++
	}
	if registry != "" {
		count++
	}
	if count > 1 {
		return fmt.Errorf("--path, --git, --registry are mutually exclusive")
	}
	if rev != "" && gitURL == "" {
		return fmt.Errorf("--rev is only valid with --git")
	}

	root, err := findProjectRoot()
	if err != nil {
		return err
	}
	m, err := readManifest(root)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", manifestName, err)
	}

	if gitURL != "" {
		if !filepath.IsAbs(gitURL) && !strings.Contains(gitURL, "://") && !strings.Contains(gitURL, ":") {
			absGit, err := filepath.Abs(gitURL)
			if err == nil {
				gitURL = filepath.ToSlash(filepath.Clean(absGit))
			}
		}
		if version == "" {
			version = "*"
		}
		target := filepath.Join(root, "lib", name)
		cloneRef := rev
		if cloneRef == "" {
			tags := remoteTagVersions(gitURL)
			if len(tags) == 0 {
				return fmt.Errorf("no semver tags found in %s (use --rev for a pinned checkout)", gitURL)
			}
			best, ok := PickNewest(tags, parseRange(version))
			if !ok {
				return fmt.Errorf("no tag of %s satisfies %q", name, version)
			}
			tag, err := remoteTagForVersion(gitURL, best)
			if err != nil {
				return err
			}
			cloneRef = tag
		}
		if err := cloneGit(gitURL, target, cloneRef); err != nil {
			return err
		}
		m.Deps[name] = Dep{Git: gitURL, Version: version, Rev: rev}
		if err := saveDependencyChange(root, m, name, nil); err != nil {
			return err
		}
		// populate shared cache (best-effort)
		if rl, err := readLock(root); err == nil {
			if ld, ok := rl.Dependencies[name]; ok && ld.Source != "" {
				tgt := target
				if !filepath.IsAbs(tgt) {
					tgt = filepath.Join(root, tgt)
				}
				if cachePath, err := frozenCacheDir(name, ld); err == nil {
					_ = saveVerifiedFrozenCache(cachePath, tgt, ld.Checksum)
				}
			}
		}
		fmt.Printf("Added %s (%s) from %s -> lib/%s\n", name, version, gitURL, name)
		return nil
	}

	if registry != "" {
		if version == "" {
			version = "*"
		}
		if !validRange(version) {
			return fmt.Errorf("invalid version range: %s", version)
		}
		if strings.HasPrefix(registry, "http://") || strings.HasPrefix(registry, "https://") {
			// ---- HTTP registry ----
			idx, err := httpRegistryIndex(registry, name)
			if err != nil {
				return fmt.Errorf("read registry index: %w", err)
			}
			raw, _ := idx["versions"].([]interface{})
			cands := []Version{}
			for _, v := range raw {
				if ps, ok := v.(string); ok {
					if pv, err := parseVersion(ps); err == nil {
						cands = append(cands, pv)
					}
				}
			}
			if len(cands) == 0 {
				return fmt.Errorf("registry package %s has no versions", name)
			}
			best, ok := PickNewest(cands, parseRange(version))
			if !ok {
				return fmt.Errorf("no registry version of %s satisfies %q", name, version)
			}
			bestStr := best.String()
			target := filepath.Join(root, "lib", name)
			if err := installRegistryPackage(target, "", func(next string) error {
				return httpFetchTarball(registry, name, bestStr, next)
			}); err != nil {
				return fmt.Errorf("fetch registry package: %w", err)
			}
			if err := recordRegistryAdd(root, m, name, version, bestStr, registry, "registry+"+registryScheme(registry)+"+"+registry, target); err != nil {
				return err
			}
			fmt.Printf("Added %s (%s) from registry %s -> lib/%s\n", name, bestStr, registry, name)
			return nil
		}
		absReg, err := filepath.Abs(registry)
		if err != nil {
			return err
		}
		if err != nil {
			return err
		}
		absReg = filepath.ToSlash(filepath.Clean(absReg))
		pkgRoot := filepath.Join(absReg, name)
		fi, err := os.Stat(pkgRoot)
		if err != nil || !fi.IsDir() {
			return fmt.Errorf("registry package %s not found at %s", name, pkgRoot)
		}
		idx, err := registryReadIndex(pkgRoot)
		if err != nil {
			return fmt.Errorf("read registry index: %w", err)
		}
		cands := []Version{}
		for _, v := range idx["versions"] {
			if pv, err := parseVersion(v); err == nil {
				cands = append(cands, pv)
			}
		}
		if len(cands) == 0 {
			return fmt.Errorf("registry package %s has no versions", name)
		}
		best, ok := PickNewest(cands, parseRange(version))
		if !ok {
			return fmt.Errorf("no registry version of %s satisfies %q", name, version)
		}
		bestStr := best.String()
		versionDir := filepath.Join(pkgRoot, "versions", bestStr)
		// if no versions subdir, treat package root itself as source
		if info, err := os.Stat(versionDir); err != nil || !info.IsDir() {
			versionDir = pkgRoot
		}
		target := filepath.Join(root, "lib", name)
		if err := os.RemoveAll(target); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := copyTree(versionDir, target); err != nil {
			return fmt.Errorf("materialize registry package: %w", err)
		}
		if err := recordRegistryAdd(root, m, name, version, bestStr, absReg, "registry+file+"+absReg, target); err != nil {
			return err
		}
		fmt.Printf("Added %s (%s) from registry %s -> lib/%s\n", name, bestStr, absReg, name)
		return nil
	}

	abs, err := resolveDepDir(root, path)
	if err != nil {
		return err
	}
	if err != nil {
		return err
	}
	if version == "" {
		version = detectVersion(abs)
	}

	// Store paths relative to the project root so the lock stays relocatable;
	// the compiler joins a relative path against the lock's own directory.
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		rel = abs
	}
	m.Deps[name] = Dep{Path: rel, Version: version}
	if err := saveDependencyChange(root, m, name, nil); err != nil {
		return err
	}
	fmt.Printf("Added %s (%s) -> %s\n", name, version, rel)
	return nil
}

// recordRegistryAdd pins the content actually materialized for this one dep.
func recordRegistryAdd(root string, m *Manifest, name, versionRange, revision, registry, source, target string) error {
	checksum, err := checksumDir(target)
	if err != nil {
		return fmt.Errorf("checksum for %s: %w", name, err)
	}
	version := revision
	if declared := detectVersion(target); declared != "0.0.0" {
		version = declared
	}
	path := filepath.ToSlash(filepath.Join("lib", name))
	m.Deps[name] = Dep{Path: path, Registry: registry, Version: versionRange}
	return saveDependencyChange(root, m, name, &LockDep{
		Path: path, Version: version, Rev: revision, Source: source, Checksum: checksum,
	})
}

// resolveDepDir validates a dependency directory and returns its absolute path.
func resolveDepDir(root, path string) (string, error) {
	abs := path
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, path)
	}
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("dependency directory not found: %s", path)
	}
	if !hasAevSource(abs) {
		return "", fmt.Errorf("no .aev source found in %s", path)
	}
	return filepath.Abs(abs)
}

// hasAevSource reports whether a package directory has an entry point (lib.aev)
// or any top-level .aev file — the minimum for the compiler to import it.
func hasAevSource(dir string) bool {
	if fileExists(filepath.Join(dir, "lib.aev")) || fileExists(filepath.Join(dir, "lib", "lib.aev")) {
		return true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".aev") {
			return true
		}
	}
	return false
}

// detectVersion reads a dependency's own aevix.toml for its declared version,
// falling back to 0.0.0 so a path dep is always pinned to something.
func detectVersion(dir string) string {
	if m, err := readManifest(dir); err == nil && m.Version != "" {
		return m.Version
	}
	return "0.0.0"
}

// resolveLockVersion chooses a version for a local path dependency.
func resolveLockVersion(root string, d Dep) string {
	p := d.Path
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	// "update": pick the newest git tag that satisfies the declared range.
	if cands := gitTagVersions(p); len(cands) > 0 {
		rc := parseRange(d.Version)
		if best, ok := PickNewest(cands, rc); ok {
			return best.String()
		}
	}
	v := strings.TrimSpace(d.Version)
	if v == "" || v == "*" || strings.EqualFold(v, "latest") {
		v = detectVersion(p)
	}
	return v
}

// buildLock keeps existing pins unless the command explicitly refreshes them.
// A registry add supplies a newly verified pin; generic refresh must never
// replace an existing registry pin with a path-only entry.
func buildLock(root string, m *Manifest, refresh func(string) bool, overrideName string, override *LockDep) (*Lock, error) {
	previous, err := readLock(root)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("cannot read %s: %w", lockName, err)
	}
	l := &Lock{Name: m.Name, Version: m.Version, ManifestHash: manifestFingerprint(m), Dependencies: map[string]LockDep{}}
	for _, name := range sortedKeys(m.Deps) {
		if name == overrideName && override != nil {
			l.Dependencies[name] = *override
			continue
		}
		d := m.Deps[name]
		if previous != nil {
			if ld, ok := previous.Dependencies[name]; ok && (d.Registry != "" || !refresh(name)) {
				l.Dependencies[name] = ld
				continue
			}
		}
		if d.Registry != "" {
			return nil, fmt.Errorf("registry dependency %s is missing from %s; re-add it with --registry", name, lockName)
		}
		if d.Git != "" {
			ld, err := resolveGitLock(root, name, d)
			if err != nil {
				return nil, err
			}
			l.Dependencies[name] = ld
			continue
		}
		l.Dependencies[name] = LockDep{
			Version: resolveLockVersion(root, d),
			Path:    d.Path,
		}
	}
	return l, nil
}

func saveDependencyChange(root string, m *Manifest, name string, override *LockDep) error {
	l, err := buildLock(root, m, func(candidate string) bool { return candidate == name }, name, override)
	if err != nil {
		return err
	}
	if err := writeManifest(root, m); err != nil {
		return err
	}
	return writeLock(root, l)
}

func cmdRemove(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: aevix-pm remove <name>")
	}
	name := args[0]
	root, err := findProjectRoot()
	if err != nil {
		return err
	}
	m, err := readManifest(root)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", manifestName, err)
	}
	if _, ok := m.Deps[name]; !ok {
		return fmt.Errorf("dependency %q is not declared in %s", name, manifestName)
	}
	delete(m.Deps, name)
	if err := saveDependencyChange(root, m, name, nil); err != nil {
		return err
	}
	fmt.Printf("Removed %s\n", name)
	return nil
}

func cmdList(args []string) error {
	root, err := findProjectRoot()
	if err != nil {
		return err
	}
	m, err := readManifest(root)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", manifestName, err)
	}
	if len(m.Deps) == 0 {
		fmt.Printf("%s (%s) has no dependencies\n", m.Name, m.Version)
		return nil
	}
	for _, name := range sortedKeys(m.Deps) {
		d := m.Deps[name]
		src := d.Path
		if d.Git != "" {
			src = d.Git
		}
		if d.Version != "" {
			fmt.Printf("%s %s -> %s\n", name, d.Version, src)
		} else {
			fmt.Printf("%s -> %s\n", name, src)
		}
	}
	return nil
}

// cmdInstall materializes every remote dependency pinned in aevix.lock. It never
// re-resolves versions: the lock is the contract, so an install on another
// machine produces the same source tree.
func cmdInstall(args []string) error {
	locked, offline := false, false
	for _, arg := range args {
		switch {
		case arg == "--locked" && !locked:
			locked = true
		case arg == "--offline" && !offline:
			offline = true
		default:
			return fmt.Errorf("unexpected install argument %q", arg)
		}
	}
	root, err := findProjectRoot()
	if err != nil {
		return err
	}
	if locked || offline {
		l, err := readFrozenLock(root)
		if err != nil {
			return fmt.Errorf("cannot read %s: %w", lockName, err)
		}
		m, err := readFrozenManifest(root)
		if err != nil {
			return err
		}
		if err := validateFrozenLock(root, m, l); err != nil {
			return err
		}
		return installFrozen(root, m, l, offline)
	}
	l, err := readLock(root)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", lockName, err)
	}
	for _, pin := range l.Dependencies {
		if strings.HasPrefix(pin.Source, catalogLockPrefix) {
			return cmdInstall([]string{"--locked"})
		}
	}
	installed := 0
	for _, name := range sortedLockKeys(l.Dependencies) {
		if !validDepName(name) {
			return fmt.Errorf("invalid package name %q in %s", name, lockName)
		}
		dep := l.Dependencies[name]
		if dep.Source == "" {
			continue
		}
		target, abs, vendored, err := lockedInstallDestination(root, name, dep.Path)
		if err != nil {
			return fmt.Errorf("install %s: %w", name, err)
		}
		if vendored {
			if info, err := os.Stat(abs); err != nil || !info.IsDir() {
				return fmt.Errorf("install %s: missing vendored package", name)
			}
			if dep.Checksum != "" {
				if err := checkInstalledChecksum(abs, dep.Checksum); err != nil {
					return fmt.Errorf("install %s: %w", name, err)
				}
			}
			installed++
			continue
		}
		if path, err := frozenCacheDir(name, dep); err == nil {
			if strings.HasPrefix(dep.Source, "git+") && gitCommitPattern.MatchString(dep.Rev) {
				if err := installRegistryPackage(abs, dep.Checksum, func(dst string) error {
					_, err := stageFrozenPackage(dst, name, dep, false)
					return err
				}); err != nil {
					return fmt.Errorf("install %s: %w", name, err)
				}
				_ = saveVerifiedFrozenCache(path, abs, dep.Checksum)
				fmt.Printf("installed %s (%s) -> %s\n", name, dep.Version, target)
				installed++
				continue
			}
		}
		if strings.HasPrefix(dep.Source, "git+") {
			url := strings.TrimPrefix(dep.Source, "git+")
			ref := dep.Rev
			if ref == "" {
				ref = dep.Version
			}
			usedCache := false
			if cacheContains(name, dep.Version, ref) {
				if err := materializeFromCache(name, dep.Version, ref, abs); err == nil {
					usedCache = true
					fmt.Printf("installed %s (%s) from cache -> %s\n", name, dep.Version, target)
				}
			}
			if !usedCache {
				if err := cloneGit(url, abs, ref); err != nil {
					return fmt.Errorf("install %s: %w", name, err)
				}
				if cached := materializeToCache(name, dep.Version, ref, abs); cached != "" {
					fmt.Printf("cached %s -> %s\n", name, cached)
				}
				fmt.Printf("installed %s (%s) -> %s\n", name, dep.Version, target)
			}
			installed++
			continue
		}
		if after, ok := strings.CutPrefix(dep.Source, "registry+"); ok {
			kind, registry, split := strings.Cut(after, "+")
			if !split || registry == "" {
				return fmt.Errorf("install %s: invalid registry source", name)
			}
			version := dep.Rev
			if version == "" {
				version = dep.Version
			}
			if !validRegistryVersion(version) {
				return fmt.Errorf("install %s: invalid pinned registry version %q", name, version)
			}
			if err := installLockedRegistry(name, version, abs, dep.Checksum, func(next string) error {
				switch kind {
				case "file":
					src := filepath.Join(registry, name, "versions", version)
					if info, err := os.Stat(src); err != nil || !info.IsDir() {
						src = filepath.Join(registry, name)
					}
					return copyTree(src, next)
				case "http", "https":
					return httpFetchTarball(registry, name, version, next)
				default:
					return fmt.Errorf("unsupported registry scheme %q", kind)
				}
			}); err != nil {
				return fmt.Errorf("install %s from registry: %w", name, err)
			}
			if path, err := frozenCacheDir(name, dep); err == nil {
				_ = saveVerifiedFrozenCache(path, abs, dep.Checksum)
			}
			fmt.Printf("installed %s (%s) from registry -> %s\n", name, version, target)
			installed++
			continue
		}
		return fmt.Errorf("unsupported source for %s: %s", name, dep.Source)
	}
	if installed == 0 {
		fmt.Println("no remote dependencies to install")
	}
	return nil
}

// lockedInstallDestination treats each lock path as descriptive, not as an
// instruction to overwrite arbitrary files. Only the package-manager-owned
// package directory or its existing vendored copy is accepted.
func lockedInstallDestination(root, name, target string) (rel, abs string, vendored bool, err error) {
	want := filepath.Join("lib", name)
	vendor := filepath.Join("lib", "vendor", name)
	if target == "" {
		target = want
	}
	rel = filepath.FromSlash(target)
	switch rel {
	case want:
	case vendor:
		vendored = true
	default:
		return "", "", false, fmt.Errorf("lock path must be %q or %q", want, vendor)
	}
	for current, _, _ := strings.Cut(rel, string(os.PathSeparator)); current != ""; {
		p := filepath.Join(root, current)
		info, statErr := os.Lstat(p)
		if statErr == nil && (info.Mode()&os.ModeSymlink != 0 || !info.IsDir()) {
			return "", "", false, fmt.Errorf("not a real package directory: %s", current)
		}
		if statErr != nil && !os.IsNotExist(statErr) {
			return "", "", false, statErr
		}
		if current == rel {
			break
		}
		if current == "lib" && vendored {
			current = filepath.Join("lib", "vendor")
		} else {
			current = rel
		}
	}
	return filepath.ToSlash(rel), filepath.Join(root, rel), vendored, nil
}

func cmdVendor(args []string) error {
	root, err := findProjectRoot()
	if err != nil {
		return err
	}
	l, err := readLock(root)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", lockName, err)
	}
	if len(l.Dependencies) == 0 {
		fmt.Println("no dependencies to vendor")
		return nil
	}
	vendorDir := filepath.Join(root, "lib", "vendor")
	if err := os.MkdirAll(vendorDir, 0o755); err != nil {
		return err
	}
	for _, name := range sortedLockKeys(l.Dependencies) {
		if !validDepName(name) {
			return fmt.Errorf("invalid package name %q in %s", name, lockName)
		}
		dep := l.Dependencies[name]
		if dep.Path == "" {
			continue
		}
		// A second `vendor` run must not delete or recurse into the copy it
		// produced the first time.
		if strings.HasPrefix(filepath.ToSlash(dep.Path), "lib/vendor/") {
			fmt.Printf("already vendored %s\n", name)
			continue
		}
		srcPath := dep.Path
		if !filepath.IsAbs(srcPath) {
			srcPath = filepath.Join(root, srcPath)
		}
		target := filepath.Join(vendorDir, name)
		if err := os.RemoveAll(target); err != nil {
			return err
		}
		if err := copyTree(srcPath, target); err != nil {
			return fmt.Errorf("vendor %s: %w", name, err)
		}
		fmt.Printf("vendored %s -> %s\n", name, target)
		// Point the lock at the vendored copy so the project stays buildable
		// after the source tree is removed: offline, self-contained builds.
		dep.Path = filepath.ToSlash(filepath.Join("lib", "vendor", name))
		if dep.Source == "" {
			dep.Checksum, err = checksumDir(target)
			if err != nil {
				return fmt.Errorf("verify vendored %s: %w", name, err)
			}
		}
		l.Dependencies[name] = dep
	}
	return writeLock(root, l)
}

func copyTree(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("not a directory: %s", src)
	}
	absSrc, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	absDst, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	// Vendoring a project into its own lib/vendor tree would recurse forever.
	if absDst == absSrc || strings.HasPrefix(absDst, absSrc+string(os.PathSeparator)) {
		return fmt.Errorf("refusing to copy %s into itself", src)
	}
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// WalkDir does not follow symlinks, so this catches both a symlinked
		// file and a symlinked directory before any bytes are copied.
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to copy symlink: %s", p)
		}
		// A submodule stores .git as a file, a normal repository as a
		// directory; neither is package source.
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		// Device nodes, sockets, and FIFOs cannot be reproduced reproducibly.
		if !d.Type().IsRegular() {
			return fmt.Errorf("refusing to copy non-regular file: %s", p)
		}
		_, err = os.Stat(target)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func cmdUpdate(args []string) error {
	root, err := findProjectRoot()
	if err != nil {
		return err
	}
	m, err := readManifest(root)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", manifestName, err)
	}
	only, preview, err := updateArgs(args)
	if err != nil {
		return err
	}
	if only != "" {
		d, ok := m.Deps[only]
		if !ok {
			return fmt.Errorf("dependency %q is not declared in %s", only, manifestName)
		}
		if d.Registry != "" {
			return fmt.Errorf("updating registry dependency %s is not supported; use add with --registry to select a new version", only)
		}
	}
	if preview {
		return previewUpdate(root, m, only, os.Stdout)
	}
	// Re-materialize selected Git dependencies; refresh selected local paths
	// from their tags. Registry pins stay unchanged.
	refreshed, skipped := 0, 0
	for _, name := range sortedKeys(m.Deps) {
		d := m.Deps[name]
		if only != "" && name != only {
			continue
		}
		if d.Registry != "" {
			skipped++
			continue
		}
		refreshed++
		if d.Git == "" {
			continue
		}
		ref, err := gitUpdateRef(name, d)
		if err != nil {
			return err
		}
		if err := cloneGit(d.Git, filepath.Join(root, "lib", name), ref); err != nil {
			return fmt.Errorf("update %s: %w", name, err)
		}
	}
	l, err := buildLock(root, m, func(name string) bool { return only == "" || name == only }, "", nil)
	if err != nil {
		return err
	}
	if err := writeLock(root, l); err != nil {
		return err
	}
	if only != "" {
		fmt.Printf("Updated %s\n", only)
	} else {
		fmt.Printf("Updated %d dependencies\n", refreshed)
		if skipped > 0 {
			fmt.Printf("Kept %d registry dependencies pinned (registry update not supported)\n", skipped)
		}
	}
	return nil
}

func cmdTree(args []string) error {
	root, err := findProjectRoot()
	if err != nil {
		return err
	}
	l, err := readLock(root)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", lockName, err)
	}
	if len(l.Dependencies) == 0 {
		fmt.Printf("%s (%s) has no dependencies\n", l.Name, l.Version)
		return nil
	}
	fmt.Printf("%s (%s)\n", l.Name, l.Version)
	visited := map[string]bool{}
	for _, name := range sortedLockKeys(l.Dependencies) {
		printDepTree(root, name, l.Dependencies[name], 0, visited)
	}
	return nil
}

func printDepTree(baseDir, name string, dep LockDep, depth int, visited map[string]bool) {
	pad := strings.Repeat("    ", depth)
	if dep.Path != "" {
		fmt.Printf("%s└── %s (%s) -> %s\n", pad, name, dep.Version, dep.Path)
	} else {
		fmt.Printf("%s└── %s (%s)\n", pad, name, dep.Version)
	}
	depDir := dep.Path
	if depDir == "" {
		return
	}
	if !filepath.IsAbs(depDir) {
		depDir = filepath.Join(baseDir, depDir)
	}
	if visited[depDir] {
		return
	}
	visited[depDir] = true
	m, err := readManifest(depDir)
	if err != nil {
		// A dependency without its own manifest is a leaf.
		return
	}
	for _, childName := range sortedKeys(m.Deps) {
		child := m.Deps[childName]
		childDir := childPath(depDir, child.Path)
		childLockPath := child.Path
		if child.Path == "" && child.Git != "" {
			childDir = filepath.Join(depDir, "lib", childName)
			childLockPath = filepath.ToSlash(filepath.Join("lib", childName))
		}
		v := child.Version
		if v == "" {
			v = detectVersion(childDir)
		}
		childDep := LockDep{Path: childLockPath, Version: v}
		printDepTree(depDir, childName, childDep, depth+1, visited)
	}
}

func sortedLockKeys(m map[string]LockDep) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func cmdWhy(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: aevix-pm why <name>")
	}
	target := args[0]
	root, err := findProjectRoot()
	if err != nil {
		return err
	}
	m, err := readManifest(root)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", manifestName, err)
	}
	rootDep := map[string]Dep{}
	for k, v := range m.Deps {
		rootDep[k] = v
	}
	path, ok := findDepChain(rootDep, root, target, nil, map[string]bool{})
	if !ok {
		return fmt.Errorf("%s is not a dependency of %s", target, m.Name)
	}
	fmt.Printf("%s is required by %s: %s\n", target, m.Name, strings.Join(path, " -> "))
	return nil
}

// findDepChain returns the chain of package names from the root's direct
// dependency to target, or ok==false if target is not reachable. It guards
// against cycles.
func findDepChain(deps map[string]Dep, baseDir, target string, chain []string, visited map[string]bool) ([]string, bool) {
	// DFS with root-first chain building.
	var helper func(deps map[string]Dep, baseDir, target string, chain []string, visited map[string]bool) ([]string, bool)
	helper = func(deps map[string]Dep, baseDir, target string, chain []string, visited map[string]bool) ([]string, bool) {
		for _, name := range sortedKeys(deps) {
			d := deps[name]
			if name == target {
				return append([]string{}, append(chain, name)...), true
			}
			depDir := d.Path
			if depDir == "" && d.Git != "" {
				depDir = filepath.Join("lib", name)
			}
			if depDir == "" {
				continue
			}
			if !filepath.IsAbs(depDir) {
				depDir = filepath.Join(baseDir, depDir)
			}
			if visited[depDir] {
				continue
			}
			nextVisited := make(map[string]bool)
			for k := range visited {
				nextVisited[k] = true
			}
			nextVisited[depDir] = true
			childManifest, err := readManifest(depDir)
			if err != nil {
				continue
			}
			childChain := append([]string{}, append(chain, name)...)
			if found, ok := helper(childManifest.Deps, depDir, target, childChain, nextVisited); ok {
				return found, ok
			}
		}
		return nil, false
	}
	return helper(deps, baseDir, target, chain, visited)
}

func sortedKeys(m map[string]Dep) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// quote renders a Go-style double-quoted string for the TOML subset we emit.
func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// unquote strips one layer of double quotes from a TOML string literal.
func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var out string
		if err := json.Unmarshal([]byte(s), &out); err == nil {
			return out
		}
		return s[1 : len(s)-1]
	}
	return s
}

// cut splits s around the first occurrence of sep, reporting whether it was found.
func cut(s, sep string) (before, after string, found bool) {
	i := strings.Index(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// splitTop splits s on sep, ignoring separators that appear inside double
// quotes — enough to parse the inline tables this tool writes.
func splitTop(s string, sep byte) []string {
	var parts []string
	start := 0
	inStr, escaped := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case escaped:
			escaped = false
		case c == '\\' && inStr:
			escaped = true
		case c == '"':
			inStr = !inStr
		case c == sep && !inStr:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	parts = append(parts, s[start:])
	return parts
}

func childPath(base, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(base, p)
}
