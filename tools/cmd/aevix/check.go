package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	sema := checkNativeComponent("aevix-sema")
	if err := runTool(sema, astPath, sourcePath); err != nil {
		return fmt.Errorf("sema stage: %w", err)
	}
	return nil
}

func resolveCheckSource(source string) (string, error) {
	if source != "" {
		return filepath.Abs(source)
	}
	project, err := loadProject(workDir)
	if err != nil {
		return "", err
	}
	path, err := project.resolveSource(project.entry)
	if err == nil {
		workDir = project.root
	}
	return path, err
}
