package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

func checkSource(source string) error {
	sourcePath, err := filepath.Abs(source)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "aevix-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	astPath := filepath.Join(dir, "ast.json")
	if err := runFrontend(sourcePath, astPath, io.Discard); err != nil {
		return fmt.Errorf("parse stage: %w", err)
	}
	sema := filepath.Join(rootDir, "backend", "build", "aevix-sema")
	if runtime.GOOS == "windows" {
		sema += ".exe"
	}
	if err := runTool(sema, astPath, sourcePath); err != nil {
		return fmt.Errorf("sema stage: %w", err)
	}
	return nil
}
