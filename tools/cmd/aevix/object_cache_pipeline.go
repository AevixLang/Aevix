package main

import (
	"debug/elf"
	"debug/macho"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
)

type objectStageTrace struct{ emitted atomic.Bool }

type traceOutput struct {
	trace *objectStageTrace
	dest  io.Writer
}

func (w traceOutput) Write(p []byte) (int, error) {
	if len(p) > 0 {
		w.trace.emitted.Store(true)
	}
	return w.dest.Write(p)
}

func (t *objectStageTrace) run(stdout io.Writer, name string, args ...string) error {
	path, err := findLLVMTool(name)
	if err != nil {
		return err
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = rootDir
	cmd.Stdin = os.Stdin
	cmd.Stdout = traceOutput{t, stdout}
	cmd.Stderr = traceOutput{t, os.Stderr}
	return cmd.Run()
}

func objectCacheEligible(isolated bool, only string, profile profileOptions) bool {
	return isolated && only == "" && !profile.generate && profile.use == "" &&
		os.Getenv("AEVIX_OBJECT_CACHE") != "0" && installed() &&
		(runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" ||
			runtime.GOOS == "linux" && runtime.GOARCH == "amd64")
}

// Parse, diagnose, and lower new IR before consulting the cache. Only successful,
// quiet opt/llc results are reusable, and the platform linker always runs.
func runObjectCacheStages(stages []stage, trace *objectStageTrace, src, ast, ir, object string, profile profileOptions, verbose bool, progress io.Writer) error {
	if _, err := runStages(stages[:3], verbose, "", progress); err != nil {
		return err
	}
	memo, err := prepareInstalledObjectCache(src, ast, ir, profile)
	if err == nil && memo.restore(object) {
		if verbose {
			fmt.Fprintln(progress, "object cache hit (skipped opt and llc)")
		}
		_, err := runStages(stages[5:], verbose, "", progress)
		return err
	}
	if verbose {
		if err != nil {
			fmt.Fprintf(progress, "object cache bypass: %v\n", err)
		} else {
			fmt.Fprintln(progress, "object cache miss")
		}
	}
	if _, err := runStages(stages[3:], verbose, "", progress); err != nil {
		return err
	}
	if memo != nil && !trace.emitted.Load() {
		_ = memo.store(object)
	}
	return nil
}

// Below this size opt/llc can be quicker than re-hashing the installed LLVM
// library closure. Keep the default path predictable for very small programs.
const objectCacheMinIRBytes = 128 << 10

func prepareInstalledObjectCache(src, ast, ir string, profile profileOptions) (*objectCache, error) {
	if os.Getenv("AEVIX_OBJECT_CACHE") != "1" {
		if info, err := os.Stat(ir); err != nil || info.Size() < objectCacheMinIRBytes {
			return nil, fmt.Errorf("small or unavailable LLVM IR")
		}
	}
	if err := checkObjectCacheLoader(); err != nil {
		return nil, err
	}
	opt, err := bundledLLVMTool("opt")
	if err != nil {
		return nil, err
	}
	llc, err := bundledLLVMTool("llc")
	if err != nil {
		return nil, err
	}
	tools := []string{opt, llc}
	libs, host, err := objectToolchainLibraries(tools)
	if err != nil {
		return nil, err
	}
	options := []string{"optimizer-object-v1", host}
	options = append(options, profile.optimizeArgs([]string{"-passes=default<O2>"})...)
	if runtime.GOOS == "linux" {
		options = append(options, "-relocation-model=pic")
	}
	files := append(libs, layoutPath(rootDir))
	return prepareObjectCache(objectCacheInputs{
		ProjectRoot: workDir, Source: src, AST: ast, IR: ir,
		Manifest: filepath.Join(workDir, projectManifest), Tools: tools, ToolchainFiles: files, Options: options,
	})
}

func objectToolchainLibraries(tools []string) ([]string, string, error) {
	switch runtime.GOOS {
	case "darwin":
		deps := map[string]bool{}
		for _, tool := range tools {
			if err := collectMachOObjectLibraries(tool, deps); err != nil {
				return nil, "", err
			}
		}
		for _, tool := range tools {
			delete(deps, tool)
		}
		// Apple's sealed system libraries are tied to the macOS build. Overridden
		// loader settings are rejected before reaching here.
		version, err := exec.Command("/usr/sbin/sysctl", "-n", "kern.osversion").Output()
		if err != nil || len(version) == 0 {
			return nil, "", fmt.Errorf("unknown macOS build")
		}
		return orderedObjectLibraries(deps), strings.TrimSpace(string(version)), nil
	case "linux":
		deps := map[string]bool{}
		if _, err := os.Lstat("/etc/ld.so.preload"); !errors.Is(err, os.ErrNotExist) {
			return nil, "", fmt.Errorf("nonstandard Linux loader configuration")
		}
		if _, err := os.Stat("/etc/ld.so.cache"); err == nil {
			deps["/etc/ld.so.cache"] = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, "", err
		}
		for _, tool := range tools {
			if err := collectELFObjectLibraries(tool, deps); err != nil {
				return nil, "", err
			}
		}
		return orderedObjectLibraries(deps), "linux-loader", nil
	}
	return nil, "", fmt.Errorf("unrecognized object toolchain")
}

func orderedObjectLibraries(deps map[string]bool) []string {
	out := make([]string, 0, len(deps))
	for p := range deps {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func withinObjectToolLibraries(p string) bool {
	dir := filepath.Join(rootDir, "libexec", "aevix", "lib")
	dir, dirErr := filepath.EvalSymlinks(dir)
	p, pathErr := filepath.EvalSymlinks(p)
	if dirErr != nil || pathErr != nil {
		return false
	}
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

func collectMachOObjectLibraries(file string, seen map[string]bool) error {
	if seen[file] {
		return nil
	}
	if len(seen) >= 128 {
		return fmt.Errorf("too many Mach-O dependencies")
	}
	seen[file] = true
	binary, err := macho.Open(file)
	if err != nil {
		return err
	}
	defer binary.Close()
	for _, load := range binary.Loads {
		raw := load.Raw()
		if len(raw) < 4 {
			return fmt.Errorf("invalid Mach-O load command")
		}
		kind := binary.ByteOrder.Uint32(raw[:4])
		// LC_LOAD_DYLIB, LC_LOAD_WEAK_DYLIB, LC_REEXPORT_DYLIB,
		// LC_LAZY_LOAD_DYLIB, LC_LOAD_UPWARD_DYLIB. debug/macho exposes only
		// LC_LOAD_DYLIB directly, so include all represented dependency kinds.
		switch kind {
		case 0xc, 0x80000018, 0x8000001f, 0x20, 0x80000023:
		default:
			continue
		}
		if len(raw) < 24 {
			return fmt.Errorf("invalid Mach-O dependency command")
		}
		pos := binary.ByteOrder.Uint32(raw[8:12])
		if pos < 24 || uint64(pos) >= uint64(len(raw)) {
			return fmt.Errorf("invalid Mach-O dependency path")
		}
		dep, _, ok := strings.Cut(string(raw[pos:]), "\x00")
		if !ok || dep == "" {
			return fmt.Errorf("invalid Mach-O dependency name")
		}
		if strings.HasPrefix(dep, "/usr/lib/") || strings.HasPrefix(dep, "/System/Library/") {
			continue
		}
		suffix, ok := strings.CutPrefix(dep, "@loader_path/")
		path := filepath.Join(filepath.Dir(file), suffix)
		if !ok || !withinObjectToolLibraries(path) {
			return fmt.Errorf("untracked LLVM library %q", dep)
		}
		if err := collectMachOObjectLibraries(path, seen); err != nil {
			return err
		}
	}
	return nil
}

var objectELFSystemLibraries = map[string]bool{
	"libc.so.6": true, "libm.so.6": true, "libgcc_s.so.1": true, "libpthread.so.0": true,
	"libdl.so.2": true, "librt.so.1": true, "libstdc++.so.6": true, "ld-linux-x86-64.so.2": true,
}

// The dynamic loader uses "name => absolute path (address)"; paths can
// contain spaces and parentheses, including in an ordinary install prefix.
func parseELFDependencyLine(line string) (name, path string, skip bool, err error) {
	line = strings.TrimSpace(line)
	column := strings.LastIndex(line, " (0x")
	if column <= 0 || !strings.HasSuffix(line, ")") {
		err = fmt.Errorf("unresolved ELF dependency")
		return
	}
	address := line[column+4 : len(line)-1]
	if address == "" || strings.IndexFunc(address, func(r rune) bool {
		return r < '0' || (r > '9' && r < 'A') || (r > 'F' && r < 'a') || r > 'f'
	}) >= 0 {
		err = fmt.Errorf("invalid ELF dependency address")
		return
	}
	row := line[:column]
	if row == "linux-vdso.so.1" {
		skip = true
		return
	}
	if left, right, linked := strings.Cut(row, " => "); linked {
		name, path = strings.TrimSpace(left), right
		if len(strings.Fields(name)) != 1 || name == "" || filepath.Base(name) != name {
			err = fmt.Errorf("invalid ELF dependency name")
			return
		}
	} else {
		name, path = filepath.Base(row), row
	}
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") {
		err = fmt.Errorf("nonabsolute or invalid ELF dependency")
	}
	return
}

func collectELFObjectLibraries(tool string, deps map[string]bool) error {
	const interpreter = "/lib64/ld-linux-x86-64.so.2"
	binary, err := elf.Open(tool)
	if err != nil {
		return err
	}
	defer binary.Close()
	current := ""
	for _, program := range binary.Progs {
		if program.Type == elf.PT_INTERP && program.Filesz <= 128 {
			raw, err := io.ReadAll(program.Open())
			if err != nil {
				return err
			}
			current = strings.TrimSuffix(string(raw), "\x00")
		}
	}
	if current != interpreter {
		return fmt.Errorf("unrecognized ELF interpreter")
	}
	// The package uses the system interpreter. --list reports its actual
	// dependency resolution without running an arbitrary ldd script or main.
	cmd := exec.Command(interpreter, "--list", tool)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	report, err := cmd.Output()
	if err != nil || len(report) == 0 || len(report) > 65536 {
		return fmt.Errorf("cannot inspect bundled ELF dependencies")
	}
	count := 0
	for _, line := range strings.Split(strings.TrimSpace(string(report)), "\n") {
		name, path, skip, err := parseELFDependencyLine(line)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		if !withinObjectToolLibraries(path) {
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil || !objectELFSystemLibraries[name] ||
				!(strings.HasPrefix(resolved, "/lib/") || strings.HasPrefix(resolved, "/lib64/") ||
					strings.HasPrefix(resolved, "/usr/lib/") || strings.HasPrefix(resolved, "/usr/lib64/")) {
				return fmt.Errorf("untracked LLVM library %q", name)
			}
		}
		deps[path] = true
		count++
		if count > 128 {
			return fmt.Errorf("too many ELF dependencies")
		}
	}
	if count == 0 {
		return fmt.Errorf("empty ELF dependency closure")
	}
	return nil
}
