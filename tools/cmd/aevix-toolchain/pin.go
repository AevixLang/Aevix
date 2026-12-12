package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// A pin belongs beside the nearest project manifest, not in an arbitrary
// child directory where it would shadow the rest of the same project.
func pinToolchain(base, wd, version string, replace bool, out io.Writer) error {
	if _, err := installedCompiler(base, version); err != nil {
		return fmt.Errorf("cannot pin Aevix %s: %w", version, err)
	}
	project, err := findPinProject(wd)
	if err != nil {
		return err
	}
	pin := filepath.Join(project, ".aevix-version")
	previous, err := os.Lstat(pin)
	if err == nil {
		if !previous.Mode().IsRegular() {
			return fmt.Errorf("refusing to write a non-regular pin: %s", pin)
		}
		old, err := readSmallRegularFile(pin, 128)
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(old)) == version {
			_, err := fmt.Fprintf(out, "Aevix %s already pinned in %s\n", version, pin)
			return err
		}
		if !replace {
			return fmt.Errorf("%s already contains a different pin; use 'aevix toolchain pin --replace %s' to change it", pin, version)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	temp, err := os.CreateTemp(project, ".aevix-pin-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, writeErr := fmt.Fprintln(temp, version)
	modeErr := temp.Chmod(0644)
	closeErr := temp.Close()
	if err := errors.Join(writeErr, modeErr, closeErr); err != nil {
		return err
	}
	if previous == nil {
		// In the first-write case, never overwrite a file created concurrently.
		if err := os.Link(temp.Name(), pin); err != nil {
			return err
		}
	} else {
		now, err := os.Lstat(pin)
		if err != nil || !os.SameFile(previous, now) || previous.ModTime() != now.ModTime() || previous.Size() != now.Size() {
			return fmt.Errorf("project pin changed while writing: %s", pin)
		}
		if err := os.Rename(temp.Name(), pin); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(out, "Pinned Aevix %s in %s\n", version, pin)
	return err
}

func findPinProject(wd string) (string, error) {
	if !filepath.IsAbs(wd) {
		return "", errors.New("project directory must be absolute")
	}
	real, err := filepath.EvalSymlinks(wd)
	if err != nil {
		return "", err
	}
	for dir := real; ; dir = filepath.Dir(dir) {
		manifest := filepath.Join(dir, "aevix.toml")
		st, err := os.Lstat(manifest)
		if err == nil {
			if !st.Mode().IsRegular() {
				return "", fmt.Errorf("project manifest is not a regular file: %s", manifest)
			}
			return dir, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if dir == filepath.Dir(dir) {
			return "", fmt.Errorf("no aevix.toml found from %s; run pin inside an Aevix project", real)
		}
	}
}
