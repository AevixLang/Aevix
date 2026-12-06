package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func checkSource(source string, signatures map[string]nativeSignature) error {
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
	flags, err := writeNativeSignatures(dir, signatures)
	if err != nil {
		return err
	}
	sema := nativeComponent("aevix-sema")
	if err := runTool(sema, append([]string{astPath, sourcePath}, flags...)...); err != nil {
		return fmt.Errorf("sema stage: %w", err)
	}
	return nil
}

func resolveCheckSource(source string) (string, map[string]nativeSignature, error) {
	if source != "" {
		path, err := filepath.Abs(source)
		return path, nil, err
	}
	project, err := loadProject(workDir)
	if err != nil {
		return "", nil, err
	}
	path, err := project.resolveSource(project.entry)
	if err == nil {
		workDir = project.root
	}
	return path, project.signatures, err
}
