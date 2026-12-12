package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Only dependency intent is hashed: comments, build commands and ordering do
// not change the identity of a resolved graph.
func manifestFingerprint(m *Manifest) string {
	encoded, _ := json.Marshal(m)
	return fmt.Sprintf("sha256:%x", sha256.Sum256(encoded))
}

// readFrozenManifest validates the package and dependency part of the
// manifest, leaving other tables (such as build and test) to the compiler CLI.
func readFrozenManifest(root string) (*Manifest, error) {
	data, err := os.ReadFile(filepath.Join(root, manifestName))
	if err != nil {
		return nil, err
	}
	m := &Manifest{Deps: map[string]Dep{}}
	var section string
	tables := map[string]bool{}
	keys := map[string]bool{}
	for i, raw := range strings.Split(string(data), "\n") {
		line := manifestSyntax(raw)
		if line == "" {
			continue
		}
		if name, ok := manifestSection(line); ok {
			section = name
			if section == "package" || section == "dependencies" {
				if tables[section] {
					return nil, fmt.Errorf("%s:%d: repeated [%s]", manifestName, i+1, section)
				}
				tables[section] = true
			}
			continue
		}
		if section != "package" && section != "dependencies" {
			continue
		}
		key, value, ok := cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		qualified := section + "." + key
		if !ok || key == "" || keys[qualified] {
			return nil, fmt.Errorf("%s:%d: malformed or repeated %s", manifestName, i+1, qualified)
		}
		keys[qualified] = true
		if section == "package" {
			if key != "name" && key != "version" {
				// Package descriptions and other metadata do not affect pins.
				continue
			}
			s, err := frozenString(value)
			if err != nil || s == "" {
				return nil, fmt.Errorf("%s:%d: invalid %s", manifestName, i+1, qualified)
			}
			if key == "name" {
				m.Name = s
			} else {
				m.Version = s
			}
			continue
		}
		if !validDepName(key) || key == "std" {
			return nil, fmt.Errorf("%s:%d: invalid dependency name %q", manifestName, i+1, key)
		}
		d, err := frozenDependency(value)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %s: %w", manifestName, i+1, key, err)
		}
		m.Deps[key] = d
	}
	return m, nil
}

func frozenString(raw string) (string, error) {
	if len(raw) < 2 || raw[0] != '"' {
		return "", fmt.Errorf("expected a double-quoted string")
	}
	var s string
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return "", err
	}
	if strings.ContainsAny(s, "\x00\r\n") {
		return "", fmt.Errorf("control character in string")
	}
	return s, nil
}

func frozenDependency(raw string) (Dep, error) {
	var d Dep
	if len(raw) < 2 || raw[0] != '{' || raw[len(raw)-1] != '}' {
		return d, fmt.Errorf("expected an inline dependency table")
	}
	seen := map[string]bool{}
	for _, part := range splitTop(raw[1:len(raw)-1], ',') {
		key, value, ok := cut(part, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || seen[key] {
			return d, fmt.Errorf("malformed or repeated key %q", key)
		}
		seen[key] = true
		s, err := frozenString(value)
		if err != nil || s == "" {
			return d, fmt.Errorf("invalid string for %q", key)
		}
		switch key {
		case "path":
			d.Path = s
		case "git":
			d.Git = s
		case "registry":
			d.Registry = s
		case "rev":
			d.Rev = s
		case "version":
			d.Version = s
		default:
			return d, fmt.Errorf("unknown dependency key %q", key)
		}
	}
	if d.Git != "" && (d.Path != "" || d.Registry != "") ||
		d.Git == "" && d.Registry == "" && d.Path == "" ||
		d.Git == "" && d.Rev != "" {
		return d, fmt.Errorf("expected one source (path, git, or registry); rev is only for Git")
	}
	if d.Version != "" && !validRange(d.Version) {
		return d, fmt.Errorf("invalid version range %q", d.Version)
	}
	return d, nil
}

func readFrozenLock(root string) (*Lock, error) {
	data, err := os.ReadFile(filepath.Join(root, lockName))
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	var readObject func(level int) error
	readObject = func(level int) error {
		start, err := decoder.Token()
		if err != nil {
			return err
		}
		if start != json.Delim('{') {
			return fmt.Errorf("expected a lock object but got %v", start)
		}
		keys := map[string]bool{}
		for decoder.More() {
			rawKey, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := rawKey.(string)
			if !ok || keys[key] {
				return fmt.Errorf("duplicate or invalid lock key %q", rawKey)
			}
			keys[key] = true
			if level == 0 && key == "dependencies" || level == 1 {
				if level == 1 && !validDepName(key) {
					return fmt.Errorf("invalid dependency key %q", key)
				}
				if err := readObject(level + 1); err != nil {
					return err
				}
				continue
			}
			switch level {
			case 0:
				if key != "name" && key != "version" && key != "manifest_hash" {
					return fmt.Errorf("unknown lock key %q", key)
				}
			case 2:
				switch key {
				case "version", "path", "source", "rev", "checksum", "requested_rev", "archive_sha256", "publisher":
				default:
					return fmt.Errorf("unknown pin key %q", key)
				}
			}
			value, err := decoder.Token()
			if err != nil {
				return err
			}
			str, ok := value.(string)
			if !ok || strings.ContainsAny(str, "\x00\r\n") {
				return fmt.Errorf("invalid lock value for %q", key)
			}
		}
		_, err = decoder.Token()
		return err
	}
	if err := readObject(0); err != nil {
		return nil, fmt.Errorf("cannot parse %s: %w", lockName, err)
	}
	var lock Lock
	if err := json.Unmarshal(data, &lock); err != nil {
		return nil, fmt.Errorf("cannot parse %s: %w", lockName, err)
	}
	return &lock, nil
}

func validateFrozenLock(root string, m *Manifest, l *Lock) error {
	if m.Name != l.Name || m.Version != l.Version {
		return fmt.Errorf("stale %s: [package] name/version differ from %s", lockName, manifestName)
	}
	for _, name := range sortedKeys(m.Deps) {
		d := m.Deps[name]
		pin, ok := l.Dependencies[name]
		if !ok {
			return fmt.Errorf("stale %s: %s has no pin", lockName, name)
		}
		if err := validateFrozenPin(root, name, d, pin); err != nil {
			return fmt.Errorf("stale %s: %s: %w", lockName, name, err)
		}
	}
	for _, name := range sortedLockKeys(l.Dependencies) {
		if _, ok := m.Deps[name]; !ok {
			return fmt.Errorf("stale %s: undeclared pin %s", lockName, name)
		}
	}
	if l.ManifestHash != "" && l.ManifestHash != manifestFingerprint(m) {
		return fmt.Errorf("stale %s: dependency declarations changed; refresh the lock explicitly", lockName)
	}
	return nil
}

func validateFrozenPin(root, name string, d Dep, pin LockDep) error {
	v, err := parseVersion(pin.Version)
	if err != nil || !parseRange(d.Version).Satisfies(v) {
		return fmt.Errorf("pinned version %q does not satisfy %q", pin.Version, d.Version)
	}
	if strings.HasPrefix(d.Registry, catalogManifestPrefix) {
		if pin.RequestedRev != "" {
			return fmt.Errorf("catalog pins cannot override the signed source commit")
		}
		if err := validCatalogLockBinding(d.Registry, pin); err != nil {
			return err
		}
		_, _, _, err := lockedInstallDestination(root, name, pin.Path)
		return err
	}
	if pin.ArchiveSHA != "" || pin.Publisher != "" {
		return fmt.Errorf("catalog metadata present on a non-catalog dependency")
	}
	switch {
	case d.Git != "":
		if pin.Source != "git+"+d.Git || pin.Rev == "" {
			return fmt.Errorf("Git source or revision changed")
		}
		if d.Rev != "" && pin.Rev != d.Rev && pin.RequestedRev != d.Rev {
			return fmt.Errorf("declared Git revision differs from the lock")
		}
	case d.Registry != "":
		wantKind := "file"
		if isHTTPUrl(d.Registry) {
			wantKind = registryScheme(d.Registry)
		}
		if pin.Source != "registry+"+wantKind+"+"+d.Registry {
			return fmt.Errorf("registry source changed")
		}
		if d.Path != "" && filepath.Clean(d.Path) != filepath.Join("lib", name) &&
			filepath.Clean(d.Path) != filepath.Clean(pin.Path) {
			return fmt.Errorf("registry materialization path changed")
		}
		if !isSHA256Checksum(pin.Checksum) {
			return fmt.Errorf("missing or invalid registry checksum; re-add the package")
		}
		if pin.Rev != "" {
			revision, err := parseVersion(pin.Rev)
			if err != nil || !revision.Equal(v) {
				return fmt.Errorf("registry revision %q conflicts with version %q", pin.Rev, pin.Version)
			}
		}
	default:
		if pin.Source != "" || pin.Rev != "" || pin.Path == "" {
			return fmt.Errorf("expected a local path")
		}
		got := filepath.Clean(childPath(root, pin.Path))
		want := filepath.Clean(childPath(root, d.Path))
		vendor := filepath.Join(root, "lib", "vendor", name)
		if got != want {
			if got != vendor || !isSHA256Checksum(pin.Checksum) {
				return fmt.Errorf("local path changed or vendored snapshot is not verified; vendor the dependency again")
			}
			if _, _, _, err := lockedInstallDestination(root, name, pin.Path); err != nil {
				return err
			}
			if err := verifyRegistryChecksum(got, pin.Checksum); err != nil {
				return err
			}
		}
		if _, err := resolveDepDir(root, pin.Path); err != nil {
			return err
		}
	}
	return nil
}

func isSHA256Checksum(sum string) bool {
	hash, ok := strings.CutPrefix(sum, "sha256:")
	return ok && len(hash) == 64 && strings.IndexFunc(hash, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f')
	}) < 0
}
