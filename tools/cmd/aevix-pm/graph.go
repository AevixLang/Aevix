package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The compiler consumes one flat root lock. This deliberately constrained
// graph requires the root to pin every package, including indirect ones; it
// validates declared edges rather than selecting a different version mid-install.
func validateInstalledGraph(root string, m *Manifest, l *Lock, folders map[string]string) error {
	active, visited := map[string]bool{}, map[string]bool{}
	rootIdentity, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	var visit func(name string, chain []string) error
	visit = func(name string, chain []string) error {
		chain = append(chain, name)
		display := strings.Join(chain, " -> ")
		if active[name] || name == m.Name {
			return fmt.Errorf("dependency cycle: %s", display)
		}
		if visited[name] {
			return nil
		}
		dir, ok := folders[name]
		if !ok {
			return fmt.Errorf("missing materialization for %s", display)
		}
		identity, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return fmt.Errorf("%s: %w", display, err)
		}
		if identity == rootIdentity {
			return fmt.Errorf("dependency cycle: %s points back to the project", display)
		}
		// A nested lock changes compiler resolution; a legacy remote package
		// with its own lock must be republished so only the root lock is read.
		if err := findNestedPackageLock(dir); err != nil {
			return fmt.Errorf("%s: %w", display, err)
		}
		pkg, err := readFrozenManifest(dir)
		if os.IsNotExist(err) {
			visited[name] = true // older .aev libraries may not have a manifest
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", display, err)
		}
		wantName := name
		if qualified, catalog := strings.CutPrefix(l.Dependencies[name].Source, catalogLockPrefix); catalog {
			_, wantName, _ = strings.Cut(qualified, "/")
		}
		if pkg.Name != "" && pkg.Name != wantName {
			return fmt.Errorf("dependency identity conflict: %s declares package %q", display, pkg.Name)
		}
		active[name] = true
		defer delete(active, name)
		for _, child := range sortedKeys(pkg.Deps) {
			childDisplay := display + " -> " + child
			if active[child] || child == m.Name {
				return fmt.Errorf("dependency cycle: %s", childDisplay)
			}
			pin, ok := l.Dependencies[child]
			if !ok {
				return fmt.Errorf("unresolved transitive dependency: %s; add %s to the root manifest and lock", childDisplay, child)
			}
			d := pkg.Deps[child]
			version, err := parseVersion(pin.Version)
			if err != nil || !parseRange(d.Version).Satisfies(version) {
				return fmt.Errorf("dependency source or version conflict: %s requires %q; root pins %s", childDisplay, d.Version, pin.Version)
			}
			if d.Git == "" && d.Registry == "" {
				// A working-tree path is meaningful only if it resolves to the
				// exact same live path pinned at the root. Published libraries
				// must use a registry or Git source for indirect dependencies.
				want, lhsErr := filepath.EvalSymlinks(childPath(dir, d.Path))
				got, rhsErr := filepath.EvalSymlinks(folders[child])
				if lhsErr != nil || rhsErr != nil || want != got || pin.Source != "" {
					return fmt.Errorf("dependency source or version conflict: %s (local path is not the same root pin)", childDisplay)
				}
			} else if err := validateFrozenPin(root, child, d, pin); err != nil {
				return fmt.Errorf("dependency source or version conflict: %s: %w", childDisplay, err)
			}
			// Copy the chain to protect it from a sibling append.
			if err := visit(child, append([]string(nil), chain...)); err != nil {
				return err
			}
		}
		visited[name] = true
		return nil
	}
	for _, name := range sortedLockKeys(l.Dependencies) {
		if err := visit(name, []string{m.Name}); err != nil {
			return err
		}
	}
	return nil
}

func findNestedPackageLock(root string) error {
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" && d.IsDir() {
			return filepath.SkipDir
		}
		if d.Name() == lockName {
			lock, err := readFrozenLock(filepath.Dir(path))
			if err != nil {
				return fmt.Errorf("package has invalid nested %s: %w", lockName, err)
			}
			if len(lock.Dependencies) != 0 {
				return fmt.Errorf("package has its own %s with dependency pins; distribute source without a nested package lock", lockName)
			}
		}
		return nil
	})
}
