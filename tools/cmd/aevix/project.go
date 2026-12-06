package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const projectManifest = "aevix.toml"

type projectConfig struct {
	root       string
	entry      string
	tests      []string
	linkFiles  []string
	signatures map[string]nativeSignature
}

func loadProject(dir string) (projectConfig, error) {
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return projectConfig{}, err
	}
	base, err = filepath.Abs(base)
	if err != nil {
		return projectConfig{}, err
	}
	for dir := base; ; dir = filepath.Dir(dir) {
		path := filepath.Join(dir, projectManifest)
		info, err := os.Lstat(path)
		if err == nil {
			if !info.Mode().IsRegular() {
				return projectConfig{}, fmt.Errorf("%s must be a regular file", path)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return projectConfig{}, err
			}
			cfg, err := parseProjectManifest(data)
			if err != nil {
				return projectConfig{}, fmt.Errorf("%s: %w", path, err)
			}
			cfg.root = dir
			return cfg, nil
		}
		if !os.IsNotExist(err) {
			return projectConfig{}, err
		}
		if filepath.Dir(dir) == dir {
			return projectConfig{}, fmt.Errorf("no %s in %s or its parents; pass a source file or initialize a project", projectManifest, base)
		}
	}
}

// parseProjectManifest reads the build/test subset of the package manifest.
// The package manager owns all other sections, including dependency metadata.
func parseProjectManifest(data []byte) (projectConfig, error) {
	cfg := projectConfig{entry: "main.aev"}
	lines := strings.Split(string(data), "\n")
	section := ""
	seen := map[string]bool{}
	for i := 0; i < len(lines); i++ {
		line := trimManifestComment(lines[i])
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			if section == "build" || section == "test" || section == "native" {
				if seen[section] {
					return cfg, fmt.Errorf("line %d: duplicate [%s] section", i+1, section)
				}
				seen[section] = true
			}
			continue
		}
		if section != "build" && section != "test" && section != "native" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		label := section + "." + key
		row := i + 1
		if !ok || seen[label] {
			return cfg, fmt.Errorf("line %d: missing or duplicate setting %q", row, label)
		}
		seen[label] = true
		if section == "native" {
			if cfg.signatures == nil {
				cfg.signatures = make(map[string]nativeSignature)
			}
			if len(cfg.signatures) == maxNativeSignatures {
				return cfg, fmt.Errorf("line %d: too many native symbols", row)
			}
			signature, err := parseNativeSignature(key, value)
			if err != nil {
				return cfg, fmt.Errorf("line %d: %w", row, err)
			}
			cfg.signatures[key] = signature
			continue
		}
		switch label {
		case "build.entry":
			if !strings.HasPrefix(value, "\"") || json.Unmarshal([]byte(value), &cfg.entry) != nil || cfg.entry == "" {
				return cfg, fmt.Errorf("line %d: build.entry must be a double-quoted source path", row)
			}
		case "test.files", "build.link_files":
			if !strings.HasPrefix(value, "[") {
				return cfg, fmt.Errorf("line %d: %s must be an array of double-quoted paths", row, label)
			}
			for !strings.HasSuffix(value, "]") && i+1 < len(lines) {
				i++
				value += " " + trimManifestComment(lines[i])
				value = strings.TrimSpace(value)
			}
			// TOML permits a trailing comma in an array.
			if strings.HasSuffix(value, "]") {
				inside := strings.TrimSpace(strings.TrimSuffix(value, "]"))
				value = strings.TrimSuffix(inside, ",") + "]"
			}
			var files []string
			if json.Unmarshal([]byte(value), &files) != nil {
				return cfg, fmt.Errorf("line %d: %s must be an array of double-quoted paths", row, label)
			}
			if label == "build.link_files" {
				cfg.linkFiles = files
			} else {
				cfg.tests = files
			}
		default:
			return cfg, fmt.Errorf("line %d: unknown project setting %q", row, label)
		}
	}
	return cfg, nil
}

func trimManifestComment(line string) string {
	quoted, escaped := false, false
	for i, r := range line {
		switch {
		case escaped:
			escaped = false
		case r == '\\' && quoted:
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == '#' && !quoted:
			return strings.TrimSpace(line[:i])
		}
	}
	return strings.TrimSpace(line)
}

func (p projectConfig) resolveSource(path string) (string, error) {
	if !filepath.IsLocal(path) || filepath.Ext(path) != ".aev" {
		return "", fmt.Errorf("source %q must be a project-relative .aev file", path)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(p.root, path))
	if err != nil {
		return "", fmt.Errorf("source %q: %w", path, err)
	}
	rel, err := filepath.Rel(p.root, resolved)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("source %q resolves outside the project", path)
	}
	if info, err := os.Stat(resolved); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("source %q must be a regular .aev file", path)
	}
	return resolved, nil
}

func (p projectConfig) resolveLinkFiles() ([]string, error) {
	if len(p.linkFiles) == 0 {
		return nil, nil
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil, fmt.Errorf("build.link_files is not supported on %s", runtime.GOOS)
	}
	if len(p.linkFiles) > 64 {
		return nil, fmt.Errorf("build.link_files supports at most 64 inputs")
	}
	files := make([]string, 0, len(p.linkFiles))
	seen := map[string]bool{}
	for _, entry := range p.linkFiles {
		ext := filepath.Ext(entry)
		if !filepath.IsLocal(entry) || (ext != ".o" && ext != ".a") {
			return nil, fmt.Errorf("native link input %q must be a project-relative .o or .a file", entry)
		}
		candidate := filepath.Join(p.root, entry)
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			return nil, fmt.Errorf("native link input %q: %w", entry, err)
		}
		rel, err := filepath.Rel(p.root, resolved)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("native link input %q resolves outside the project", entry)
		}
		if info, err := os.Stat(resolved); err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("native link input %q must be a regular file", entry)
		}
		if seen[resolved] {
			return nil, fmt.Errorf("duplicate native link input %q", entry)
		}
		if err := validateNativeLinkFile(resolved, ext); err != nil {
			return nil, fmt.Errorf("native link input %q: %w", entry, err)
		}
		files = append(files, resolved)
		seen[resolved] = true
	}
	return files, nil
}

func executeBuild(opts buildOptions) error {
	if opts.source != "" {
		if opts.output != "" {
			return fmt.Errorf("-o is available in project mode; omit the explicit source")
		}
		_, err := buildProject(opts.source, opts.verbose, opts.stage, opts.sos, opts.sosReport, opts.profile, os.Stdout, false)
		return err
	}
	if opts.stage != "" {
		return fmt.Errorf("--stage requires an explicit source file")
	}
	project, err := loadProject(workDir)
	if err != nil {
		return err
	}
	source, err := project.resolveSource(project.entry)
	if err != nil {
		return err
	}
	linkFiles, err := project.resolveLinkFiles()
	if err != nil {
		return err
	}
	workDir = project.root
	program, err := buildProject(source, opts.verbose, "", opts.sos, opts.sosReport, opts.profile, os.Stderr, true, nativeBuildInputs{linkFiles, project.signatures})
	if err != nil {
		return err
	}
	defer os.RemoveAll(filepath.Dir(program))
	var out string
	if opts.output == "" {
		out, err = project.defaultExecutable(opts.mode)
	} else {
		out, err = filepath.Abs(opts.output)
	}
	if err != nil {
		return err
	}
	if strings.EqualFold(filepath.Ext(out), ".aev") || filepath.Base(out) == projectManifest || filepath.Base(out) == "aevix.lock" {
		return fmt.Errorf("output path %q would overwrite project input", out)
	}
	parent, parentErr := filepath.EvalSymlinks(filepath.Dir(out))
	if len(linkFiles) != 0 && parentErr != nil {
		return fmt.Errorf("resolve output directory: %w", parentErr)
	}
	for _, input := range linkFiles {
		if filepath.Join(parent, filepath.Base(out)) == input {
			return fmt.Errorf("output path %q would overwrite native link input", out)
		}
	}
	if err := publishExecutable(program, out); err != nil {
		return fmt.Errorf("write executable %q: %w", out, err)
	}
	fmt.Fprintln(os.Stdout, out)
	return nil
}

// defaultExecutable makes the generated directory without following symlinks.
// Its path is relative to the project root, not the calling directory.
func (p projectConfig) defaultExecutable(mode string) (string, error) {
	if mode == "" {
		mode = "release"
	}
	if mode != "release" && mode != "debug" {
		return "", fmt.Errorf("unknown build mode %q", mode)
	}
	dest := p.root
	for _, segment := range []string{".aevix", mode} {
		dest = filepath.Join(dest, segment)
		if err := os.Mkdir(dest, 0o755); err != nil && !os.IsExist(err) {
			return "", err
		}
		info, err := os.Lstat(dest)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("build directory %q must be a real directory, not a symlink or file", dest)
		}
	}
	name := "program"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dest, name), nil
}

func executeRun(opts runOptions) error {
	isolated := opts.source == ""
	var inputs nativeBuildInputs
	if isolated {
		p, err := loadProject(workDir)
		if err != nil {
			return err
		}
		opts.source, err = p.resolveSource(p.entry)
		if err != nil {
			return err
		}
		inputs.linkFiles, err = p.resolveLinkFiles()
		if err != nil {
			return err
		}
		inputs.signatures = p.signatures
		workDir = p.root
	}
	var progress io.Writer = io.Discard
	if opts.verbose {
		progress = os.Stderr
	}
	program, err := buildProject(opts.source, opts.verbose, "", opts.sos, false, profileOptions{}, progress, isolated, inputs)
	if err != nil {
		// Do not confuse the compiler subprocess status with an app exit status.
		return fmt.Errorf("build failed: %v", err)
	}
	if isolated {
		defer os.RemoveAll(filepath.Dir(program))
	}
	return runToolIn(workDir, program, opts.args...)
}

func executeProjectTests() error {
	project, err := loadProject(workDir)
	if err != nil {
		return err
	}
	if len(project.tests) == 0 {
		return fmt.Errorf("list at least one project test in [test] files")
	}
	sources := make([]string, 0, len(project.tests))
	seen := make(map[string]bool)
	for _, path := range project.tests {
		source, err := project.resolveSource(path)
		if err != nil {
			return fmt.Errorf("test %q: %w", path, err)
		}
		if seen[source] {
			return fmt.Errorf("duplicate test %q", path)
		}
		seen[source] = true
		sources = append(sources, source)
	}
	linkFiles, err := project.resolveLinkFiles()
	if err != nil {
		return err
	}
	workDir = project.root
	failures := 0
	for i, source := range sources {
		label := project.tests[i]
		program, err := buildProject(source, false, "", false, false, profileOptions{}, os.Stderr, true, nativeBuildInputs{linkFiles, project.signatures})
		if err == nil {
			cmd := exec.Command(program)
			cmd.Dir, cmd.Stdout, cmd.Stderr = project.root, os.Stdout, os.Stderr
			err = cmd.Run()
			_ = os.RemoveAll(filepath.Dir(program))
		}
		if err != nil {
			failures++
			fmt.Fprintf(os.Stderr, "FAIL %s: %v\n", label, err)
		} else {
			fmt.Fprintf(os.Stderr, "PASS %s\n", label)
		}
	}
	if failures > 0 {
		return fmt.Errorf("%d of %d tests failed", failures, len(sources))
	}
	fmt.Fprintf(os.Stderr, "%d project tests passed\n", len(sources))
	return nil
}

// publishExecutable promotes only complete executables. The temporary file
// lives next to the destination so the rename stays on the same filesystem.
func publishExecutable(program, destination string) error {
	in, err := os.Open(program)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(destination), ".aevix-output-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := io.Copy(tmp, in); err != nil {
		return err
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), destination)
}
