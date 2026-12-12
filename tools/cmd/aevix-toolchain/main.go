// aevix-toolchain selects installed compilers without downloading anything.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$`)

const usage = "usage: aevix-toolchain --prefix /absolute/prefix list | which [+VERSION] | pin [--replace] VERSION | install VERSION | use VERSION | run [+VERSION] <command> [arguments]"

type toolchain struct{ Version, Executable, Source string }

func main() {
	wd, err := os.Getwd()
	if err == nil {
		err = runInvocation(wd, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	}
	if err != nil {
		// Propagate an explicitly invoked subprocess exit status. Wrapped
		// activation/smoke errors carry context and must still be printed.
		if status, ok := err.(*exec.ExitError); ok && status.ExitCode() >= 0 {
			os.Exit(status.ExitCode())
		}
		fmt.Fprintln(os.Stderr, "aevix-toolchain:", err)
		os.Exit(1)
	}
}

// The installed dispatcher is a distinct executable under lib/aevix. It
// always calls the actual versioned CLI and never dispatches through PATH.
func runInvocation(wd string, args []string, in io.Reader, out, stderr io.Writer) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	if filepath.Base(exe) == "launcher" && filepath.Base(filepath.Dir(exe)) == "aevix" {
		return runLauncher(filepath.Dir(exe), wd, args, in, out, stderr)
	}
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if len(args) < 3 || args[0] != "--prefix" || !filepath.IsAbs(args[1]) {
		return errors.New(usage)
	}
	return runCLI(filepath.Join(args[1], "lib", "aevix"), wd, args[2:], in, out, stderr)
}

func runLauncher(base, wd string, args []string, in io.Reader, out, stderr io.Writer) error {
	if len(args) > 0 && args[0] == "toolchain" {
		if len(args) == 1 || len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
			_, err := fmt.Fprintln(out, "usage: aevix toolchain list | which [+VERSION] | pin [--replace] VERSION | install VERSION | use VERSION | run [+VERSION] <command> [arguments]")
			return err
		}
		return runCLI(base, wd, args[1:], in, out, stderr)
	}
	if len(args) > 0 && args[0] == "update" {
		if len(args) == 1 {
			return installStableUpdate(base, out, stderr)
		}
		if len(args) == 2 && args[1] == "--check" {
			return printUpdateCheck(base, out)
		}
		return errors.New("usage: aevix update [--check]")
	}
	override, args, err := explicitOverride(args)
	if err != nil {
		return err
	}
	selected, err := selectToolchain(base, wd, override)
	if err != nil {
		return err
	}
	return invokeCompiler(selected.Executable, wd, args, in, out, stderr)
}

func explicitOverride(args []string) (string, []string, error) {
	if len(args) == 0 || !strings.HasPrefix(args[0], "+") {
		return "", args, nil
	}
	version := strings.TrimPrefix(args[0], "+")
	if !versionPattern.MatchString(version) {
		return "", args, fmt.Errorf("invalid exact toolchain version %q", args[0])
	}
	return version, args[1:], nil
}

func invokeCompiler(executable, wd string, args []string, in io.Reader, out, stderr io.Writer) error {
	if in == os.Stdin && out == os.Stdout && stderr == os.Stderr {
		// Taking over the process preserves signals, job control and exit status.
		return execCompiler(executable, args)
	}
	cmd := exec.Command(executable, args...)
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = wd, in, out, stderr
	return cmd.Run()
}

func runCLI(base, wd string, args []string, in io.Reader, out, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	action := args[0]
	args = args[1:]
	if action == "list" && len(args) == 0 {
		versions, err := os.ReadDir(filepath.Join(base, "versions"))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		current, _ := defaultVersion(base)
		for _, version := range versions {
			if !version.IsDir() || !versionPattern.MatchString(version.Name()) {
				continue
			}
			if _, err := installedCompiler(base, version.Name()); err != nil {
				continue
			}
			marker := ""
			if version.Name() == current {
				marker = " (default)"
			}
			if _, err := fmt.Fprintln(out, version.Name()+marker); err != nil {
				return err
			}
		}
		return nil
	}
	if action == "use" {
		if len(args) != 1 || !versionPattern.MatchString(args[0]) {
			return errors.New("usage: aevix toolchain use VERSION")
		}
		current, err := defaultVersion(base)
		if err != nil {
			return err
		}
		return activateChecked(base, args[0], current, out, stderr)
	}
	if action == "install" {
		if len(args) != 1 || !stableReleaseVersion.MatchString(args[0]) {
			return errors.New("usage: aevix toolchain install VERSION")
		}
		return installFromRelease(base, args[0], out, stderr)
	}
	if action == "pin" {
		replace := len(args) == 2 && args[0] == "--replace"
		if replace {
			args = args[1:]
		}
		if len(args) != 1 || !versionPattern.MatchString(args[0]) {
			return errors.New("usage: aevix toolchain pin [--replace] VERSION")
		}
		return pinToolchain(base, wd, args[0], replace, out)
	}
	if action != "which" && action != "run" {
		return errors.New(usage)
	}
	override, args, err := explicitOverride(args)
	if err != nil {
		return err
	}
	if action == "which" && len(args) != 0 || action == "run" && len(args) == 0 {
		return errors.New(usage)
	}
	selected, err := selectToolchain(base, wd, override)
	if err != nil {
		return err
	}
	if action == "which" {
		_, err = fmt.Fprintln(out, selected.Executable)
		return err
	}
	return invokeCompiler(selected.Executable, wd, args, in, out, stderr)
}

func selectToolchain(base, wd, override string) (toolchain, error) {
	version, source := override, "command line"
	if version == "" {
		var err error
		version, source, err = findProjectVersion(wd)
		if err != nil {
			return toolchain{}, err
		}
		if version == "" {
			version, err = defaultVersion(base)
			if err != nil {
				return toolchain{}, err
			}
			source = "default"
		}
	}
	if !versionPattern.MatchString(version) {
		return toolchain{}, fmt.Errorf("invalid exact toolchain version %q", version)
	}
	exe, err := installedCompiler(base, version)
	if err != nil {
		return toolchain{}, fmt.Errorf("Aevix %s selected by %s is unavailable: %w; install that version or select a different one explicitly", version, source, err)
	}
	return toolchain{Version: version, Executable: exe, Source: source}, nil
}

func findProjectVersion(wd string) (string, string, error) {
	if !filepath.IsAbs(wd) {
		return "", "", fmt.Errorf("project directory must be absolute")
	}
	for dir := filepath.Clean(wd); ; dir = filepath.Dir(dir) {
		path := filepath.Join(dir, ".aevix-version")
		data, err := readSmallRegularFile(path, 128)
		if err == nil {
			version := strings.TrimSpace(string(data))
			if !versionPattern.MatchString(version) {
				return "", "", fmt.Errorf("invalid exact version in %s", path)
			}
			return version, path, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", "", fmt.Errorf("read project version %s: %w", path, err)
		}
		if dir == filepath.Dir(dir) {
			return "", "", nil
		}
	}
}

func defaultVersion(base string) (string, error) {
	target, err := os.Readlink(filepath.Join(base, "current"))
	if err != nil {
		return "", fmt.Errorf("no readable default toolchain: %w", err)
	}
	name := filepath.Base(target)
	if target != filepath.Join("versions", name) || !versionPattern.MatchString(name) {
		return "", fmt.Errorf("invalid default toolchain link %q", target)
	}
	return name, nil
}

func installedCompiler(base, version string) (string, error) {
	if !versionPattern.MatchString(version) {
		return "", fmt.Errorf("invalid exact version %q", version)
	}
	dir := filepath.Join(base, "versions", version)
	for _, rel := range []string{"", "share", "share/aevix", "bin"} {
		st, err := os.Lstat(filepath.Join(dir, rel))
		if err != nil {
			return "", err
		}
		if !st.IsDir() {
			return "", fmt.Errorf("toolchain directory %q is not a real directory", filepath.Join(dir, rel))
		}
	}
	raw, err := readSmallRegularFile(filepath.Join(dir, "share", "aevix", "install.json"), 4096)
	if err != nil {
		return "", err
	}
	var manifest struct {
		Schema          int
		Version, Target string
	}
	if json.Unmarshal(raw, &manifest) != nil || manifest.Schema != 1 || manifest.Version != version || manifest.Target != runtime.GOOS+"-"+runtime.GOARCH {
		return "", fmt.Errorf("installation metadata does not match version or platform")
	}
	exe := filepath.Join(dir, "bin", "aevix")
	st, err := os.Lstat(exe)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
		return "", fmt.Errorf("compiler is not a regular executable")
	}
	return exe, nil
}

func readSmallRegularFile(path string, limit int64) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > limit {
		return nil, fmt.Errorf("expected a regular file of at most %d bytes", limit)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	now, err := f.Stat()
	if err != nil || !os.SameFile(st, now) {
		return nil, fmt.Errorf("file changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file exceeds %d bytes", limit)
	}
	return data, nil
}
