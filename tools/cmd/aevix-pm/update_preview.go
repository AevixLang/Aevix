package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func updateArgs(args []string) (name string, preview bool, err error) {
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; arg {
		case "--dry-run":
			if preview {
				return "", false, fmt.Errorf("duplicate option %s", arg)
			}
			preview = true
		case "--name":
			if i+1 == len(args) || strings.HasPrefix(args[i+1], "-") {
				return "", false, fmt.Errorf("--name needs a dependency name")
			}
			i++
			if name != "" || !validDepName(args[i]) {
				return "", false, fmt.Errorf("expected a single valid dependency name")
			}
			name = args[i]
		default:
			if strings.HasPrefix(arg, "-") {
				return "", false, fmt.Errorf("unknown option %s", arg)
			}
			if name != "" || !validDepName(arg) {
				return "", false, fmt.Errorf("expected a single valid dependency name")
			}
			name = arg
		}
	}
	return name, preview, nil
}

func gitUpdateRef(name string, d Dep) (string, error) {
	if d.Rev != "" {
		return d.Rev, nil
	}
	tags := remoteTagVersions(d.Git)
	if len(tags) == 0 {
		return "", fmt.Errorf("no semver tags found in %s", d.Git)
	}
	best, ok := PickNewest(tags, parseRange(d.Version))
	if !ok {
		return "", fmt.Errorf("no tag of %s satisfies %q", name, d.Version)
	}
	return remoteTagForVersion(d.Git, best)
}

// Preview uses temporary checkouts to validate the actual candidate manifests.
// No materialization or cache write is performed in the user's project.
func previewUpdate(root string, m *Manifest, only string, out io.Writer) error {
	old, err := readLock(root)
	if err != nil {
		return fmt.Errorf("cannot preview without a readable %s: %w", lockName, err)
	}
	for _, name := range sortedLockKeys(old.Dependencies) {
		if _, declared := m.Deps[name]; !declared {
			return fmt.Errorf("cannot preserve %s: %s has a pin absent from %s; synchronize the lock first", name, lockName, manifestName)
		}
	}
	next := &Lock{Name: m.Name, Version: m.Version, ManifestHash: manifestFingerprint(m), Dependencies: map[string]LockDep{}}
	stage, err := os.MkdirTemp("", "aevix-update-preview-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	folders := map[string]string{}
	for _, name := range sortedKeys(m.Deps) {
		if !validDepName(name) {
			return fmt.Errorf("invalid dependency name %q", name)
		}
		d := m.Deps[name]
		pin, pinned := old.Dependencies[name]
		selected := d.Registry == "" && (only == "" || only == name)
		switch {
		case selected && d.Git != "":
			ref, err := gitUpdateRef(name, d)
			if err != nil {
				return err
			}
			folder := filepath.Join(stage, name)
			if err := cloneGit(d.Git, folder, ref); err != nil {
				return fmt.Errorf("preview %s: %w", name, err)
			}
			pin, err = resolveGitLockAt(folder, name, d)
			if err != nil {
				return err
			}
			folders[name] = folder
		case selected:
			pin = LockDep{Version: resolveLockVersion(root, d), Path: d.Path}
		case !pinned:
			return fmt.Errorf("cannot preserve %s: missing pin in %s", name, lockName)
		}
		if err := validateFrozenPin(root, name, d, pin); err != nil {
			return fmt.Errorf("%s -> %s: %w", m.Name, name, err)
		}
		next.Dependencies[name] = pin
		if folders[name] != "" {
			continue
		}
		if pin.Source == "" {
			folders[name] = childPath(root, pin.Path)
			continue
		}
		_, installed, vendored, err := lockedInstallDestination(root, name, pin.Path)
		if err != nil {
			return fmt.Errorf("preview %s: %w", name, err)
		}
		if pin.Checksum != "" && checkInstalledChecksum(installed, pin.Checksum) == nil {
			folders[name] = installed
			continue
		}
		if vendored {
			return fmt.Errorf("preview %s: vendored package has no verified content", name)
		}
		folder := filepath.Join(stage, name)
		if _, err := stageFrozenPackage(folder, name, pin, false); err != nil {
			return fmt.Errorf("preview %s: cannot inspect pinned package: %w", name, err)
		}
		folders[name] = folder
	}
	if err := validateInstalledGraph(root, m, next, folders); err != nil {
		return err
	}
	fmt.Fprintln(out, "Dry run; no project or cache changes.")
	for _, name := range sortedKeys(m.Deps) {
		if only != "" && only != name {
			continue
		}
		before, existed := old.Dependencies[name]
		after := next.Dependencies[name]
		switch {
		case m.Deps[name].Registry != "":
			fmt.Fprintf(out, "%s: keep registry pin %s (registry update not supported)\n", name, describeUpdatePin(after))
		case existed && before == after:
			fmt.Fprintf(out, "%s: unchanged (%s)\n", name, describeUpdatePin(after))
		case existed:
			fmt.Fprintf(out, "%s: %s -> %s\n", name, describeUpdatePin(before), describeUpdatePin(after))
		default:
			fmt.Fprintf(out, "%s: unpinned -> %s\n", name, describeUpdatePin(after))
		}
	}
	if only != "" && len(m.Deps) > 1 {
		fmt.Fprintln(out, "Other dependency pins stay unchanged.")
	}
	return nil
}

func describeUpdatePin(pin LockDep) string {
	if pin.Rev != "" {
		return pin.Version + " @" + pin.Rev
	}
	if pin.Path != "" {
		return fmt.Sprintf("%s (path %q)", pin.Version, pin.Path)
	}
	return pin.Version
}
