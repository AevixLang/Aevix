package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

var projectNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,62}$`)

func executeNew(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: aevix new <name>")
	}
	path, err := createProject(workDir, args[0])
	if err == nil {
		fmt.Fprintln(os.Stdout, path)
	}
	return err
}

func createProject(dir, name string) (_ string, err error) {
	if !projectNamePattern.MatchString(name) || !filepath.IsLocal(name) {
		return "", fmt.Errorf("project name must start with an ASCII letter and contain only letters, digits or underscores (maximum 63 characters)")
	}
	root := filepath.Join(dir, name)
	if err := os.Mkdir(root, 0o755); err != nil {
		return "", fmt.Errorf("create project %q: %w", name, err)
	}
	// Never delete anything that this invocation did not successfully create.
	created := []string{root}
	defer func() {
		if err != nil {
			for i := len(created) - 1; i >= 0; i-- {
				_ = os.Remove(created[i])
			}
		}
	}()
	for _, subdir := range []string{"src", "tests"} {
		path := filepath.Join(root, subdir)
		if err := os.Mkdir(path, 0o755); err != nil {
			return "", err
		}
		created = append(created, path)
	}
	files := []struct{ name, content string }{
		{"aevix.toml", fmt.Sprintf("[package]\nname = %q\nversion = \"0.1.0\"\nentry = \"src/main.aev\"\n\n[dependencies]\n\n[build]\nentry = \"src/main.aev\"\n\n[test]\nfiles = [\"tests/smoke.aev\"]\n", name)},
		{"src/main.aev", "print \"Hello from Aevix!\";\n"},
		{"tests/smoke.aev", "assert(6 * 7 == 42);\n"},
		{".gitignore", "/.aevix/\n/lib/\n"},
		{"README.md", fmt.Sprintf("# %s\n\nRun `aevix check`, `aevix build`, `aevix test`, and `aevix run` inside this project.\n", name)},
	}
	for _, file := range files {
		path := filepath.Join(root, filepath.FromSlash(file.name))
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return "", err
		}
		created = append(created, path)
		_, writeErr := f.WriteString(file.content)
		closeErr := f.Close()
		if writeErr != nil {
			return "", writeErr
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	return root, nil
}
