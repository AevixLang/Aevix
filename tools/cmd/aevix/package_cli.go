package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func runPackageManager(root string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	dir, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	if installedAt(dir) {
		if _, err := readInstallLayout(dir); err != nil {
			return err
		}
		dir = filepath.Join(dir, "bin")
	}
	exe := "aevix-pm"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	path := filepath.Join(dir, exe)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("matching %s is missing from this Aevix toolchain (%s); reinstall the bundle or rebuild the checkout", exe, dir)
	}
	// An absolute path deliberately avoids a different version on PATH.
	cmd := exec.Command(path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	return cmd.Run()
}
