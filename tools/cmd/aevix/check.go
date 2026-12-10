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

func resolveCheckSource(source string, projectContext bool) (string, map[string]nativeSignature, error) {
	directory := workDir
	var explicit string
	if source != "" {
		path, err := filepath.Abs(source)
		if err != nil || !projectContext {
			return path, nil, err
		}
		// Keep the final path component unresolved until project containment
		// is checked, but normalize the directory (e.g. /var on macOS).
		directory, err = filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return "", nil, err
		}
		explicit = filepath.Join(directory, filepath.Base(path))
	}
	project, err := loadProject(directory)
	if err != nil {
		return "", nil, err
	}
	target := project.entry
	if explicit != "" {
		target, err = filepath.Rel(project.root, explicit)
		if err != nil {
			return "", nil, err
		}
	}
	path, err := project.resolveSource(target)
	if err == nil {
		workDir = project.root
	}
	return path, project.signatures, err
}
