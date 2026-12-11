package main

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var rootDir string
var workDir string
var installedBuildDir string

func repoRootDir() string {
	// Locate the compiler repo from this executable's own location so that a
	// globally-installed `aevix` works from any directory.
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return executableRoot(exe)
}

// buildRoot returns the directory holding all per-source build artifacts.
// Every artifact of a build lives under here, never in the repo root.
func buildRoot() string {
	if installedBuildDir != "" {
		return installedBuildDir
	}
	return filepath.Join(os.TempDir(), "aevix-build")
}

// buildDirFor returns a stable per-source build directory, keyed by the
// absolute source path. Reusing the same directory lets `--stage` re-run a
// single stage while the other artifacts from the previous build remain.
func buildDirFor(absSrc string) string {
	h := sha1.Sum([]byte(absSrc))
	key := hex.EncodeToString(h[:])[:12]
	return filepath.Join(buildRoot(), key)
}

// stage is one step of the build pipeline. `name` is used for `--stage`
// selection and `-v` timing output; `fn` performs the step's work.
type stage struct {
	name string
	fn   func() error
}

// stageResult records how long one pipeline stage took.
type stageResult struct {
	name string
	dur  time.Duration
}

// runStages executes the given stages in order, timing each one. When
// `only` is non-empty, exactly that named stage is run (inputs are expected
// to already exist on disk). `verbose` prints per-stage timings to stdout.
// The collected timings are always returned so callers (build -v, bench)
// can present them however they like.
func runStages(stages []stage, verbose bool, only string, progress io.Writer) ([]stageResult, error) {
	selected := stages
	if only != "" {
		found := false
		for _, s := range stages {
			if s.name == only {
				selected = []stage{s}
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown stage %q (expected one of: %s)",
				only, stageNames(stages))
		}
	}
	res := make([]stageResult, 0, len(selected))
	for _, s := range selected {
		start := time.Now()
		if err := s.fn(); err != nil {
			return nil, fmt.Errorf("%s stage failed: %w", s.name, err)
		}
		r := stageResult{s.name, time.Since(start).Round(time.Millisecond)}
		res = append(res, r)
		if verbose {
			fmt.Fprintf(progress, "%s %s\n", r.name, r.dur)
		}
	}
	return res, nil
}

func stageNames(stages []stage) string {
	names := make([]string, 0, len(stages))
	for _, s := range stages {
		names = append(names, s.name)
	}
	return joinStrings(names, ", ")
}

func joinStrings(s []string, sep string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += sep
		}
		out += v
	}
	return out
}

// buildProject compiles srcFile into an executable and returns its path.
// All intermediate artifacts are written under buildDirFor(src); the repo
// root is never touched. `only` re-runs a single pipeline stage.
func buildProject(srcFile string, verbose bool, only string, sos, sosReport bool, profile profileOptions, progress io.Writer, isolated bool, projectNative ...nativeBuildInputs) (string, error) {
	backendExe := nativeComponent("aevix-backend")
	semaExe := nativeComponent("aevix-sema")

	var absSrc string
	if filepath.IsAbs(srcFile) {
		absSrc = srcFile
	} else {
		absSrc = filepath.Join(workDir, srcFile)
	}

	if sos {
		os.Setenv("AEVIX_SOS", "1")
	}

	buildDir := buildDirFor(absSrc)
	if isolated {
		if err := os.MkdirAll(buildRoot(), 0o700); err != nil {
			return "", err
		}
		var err error
		buildDir, err = os.MkdirTemp(buildRoot(), "project-")
		if err != nil {
			return "", err
		}
	} else if err := os.MkdirAll(buildDir, 0o700); err != nil {
		return "", err
	}

	astPath := filepath.Join(buildDir, "ast.json")
	irPath := filepath.Join(buildDir, "output.ll")
	objPath := filepath.Join(buildDir, "output.o")
	progOut := filepath.Join(buildDir, "program")
	if runtime.GOOS == "windows" {
		progOut += ".exe"
	}

	var inputs nativeBuildInputs
	if len(projectNative) != 0 {
		inputs = projectNative[0]
	}
	nativeFlags, err := writeNativeSignatures(buildDir, inputs.signatures)
	if err != nil {
		if isolated {
			_ = os.RemoveAll(buildDir)
		}
		return "", fmt.Errorf("prepare native signatures: %w", err)
	}
	if objectCacheEligible(isolated, only, profile) {
		trace := new(objectStageTrace)
		stages := makeStages(absSrc, astPath, irPath, objPath, progOut, backendExe, semaExe, progress, profile, inputs.linkFiles, nativeFlags, sosReport, trace.run)
		err = runObjectCacheStages(stages, trace, absSrc, astPath, irPath, objPath, profile, verbose, progress)
	} else {
		stages := makeStages(absSrc, astPath, irPath, objPath, progOut, backendExe, semaExe, progress, profile, inputs.linkFiles, nativeFlags, sosReport)
		_, err = runStages(stages, verbose, only, progress)
	}
	if err != nil {
		if isolated {
			_ = os.RemoveAll(buildDir)
		}
		return "", err
	}

	fmt.Fprintln(progress, "✅ Build complete ->", progOut)
	return progOut, nil
}

// benchSource runs the whole pipeline for `src` silently and returns the
// per-stage timings. Used by `aevix bench`.
func benchSource(src, backendExe, semaExe string) ([]stageResult, error) {
	absSrc := src
	if !filepath.IsAbs(absSrc) {
		absSrc = filepath.Join(workDir, src)
	}
	buildDir := buildDirFor(absSrc)
	if err := os.MkdirAll(buildDir, 0o700); err != nil {
		return nil, err
	}
	astPath := filepath.Join(buildDir, "ast.json")
	irPath := filepath.Join(buildDir, "output.ll")
	objPath := filepath.Join(buildDir, "output.o")
	progOut := filepath.Join(buildDir, "bench-program")
	stages := makeStages(absSrc, astPath, irPath, objPath, progOut, backendExe, semaExe, io.Discard, profileOptions{}, nil, nil, false)
	return runStages(stages, false, "", io.Discard)
}

// syntheticBenchSource generates a large flat .aev program to make the
// compile-time pipeline (parse/backend/codegen) measurable.
func syntheticBenchSource() string {
	var b strings.Builder
	b.WriteString("// synthetic bench input: flat arithmetic chain of 2000 vars\n")
	b.WriteString("hot {\n")
	b.WriteString("    let v0 = 1;\n")
	for i := 1; i < 2000; i++ {
		if i%2 == 0 {
			fmt.Fprintf(&b, "    let v%d = v%d + %d;\n", i, i-1, i)
		} else {
			fmt.Fprintf(&b, "    let v%d = v%d * 2;\n", i, i-1)
		}
	}
	fmt.Fprintf(&b, "    print v1999;\n")
	b.WriteString("}\n")
	return b.String()
}

func timingLine(res []stageResult) string {
	parts := make([]string, 0, len(res))
	for _, r := range res {
		parts = append(parts, fmt.Sprintf("%s %s", r.name, r.dur))
	}
	return joinStrings(parts, " | ")
}

// saveBenchRow appends one dated row of build timings to notes/benchmarks.md.
func saveBenchRow(src string, res []stageResult) {
	path := filepath.Join(rootDir, "notes", "benchmarks.md")
	if installed() {
		path = filepath.Join(filepath.Dir(buildRoot()), "benchmarks.md")
	}
	header := "# Aevix build benchmarks\n\nBaseline recorded by `aevix bench`.\n\n| date | source | parse | sema | backend | opt | llc | link |\n|---|---|---|---|---|---|---|---|\n"
	var existing string
	if data, err := os.ReadFile(path); err == nil {
		existing = string(data)
		if idx := strings.Index(existing, "\n| date |"); idx >= 0 {
			existing = existing[idx+1:]
		} else {
			existing = ""
		}
	}
	var parts []string
	for _, r := range res {
		parts = append(parts, r.dur.String())
	}
	if existing == "" {
		existing = header
	}
	row := fmt.Sprintf("| %s | %s | %s |\n", time.Now().Format("2006-01-02 15:04"), src, joinStrings(parts, " | "))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
		_ = os.WriteFile(path, []byte(existing+row), 0o644)
	}
}

// bench runs the pipeline on a small and a large source, prints per-stage
// timings and records them in notes/benchmarks.md (Git-ignored, local).
func bench() {
	backendExe := nativeComponent("aevix-backend")
	semaExe := nativeComponent("aevix-sema")

	smallSrc := filepath.Join(rootDir, "examples", "quick_start.aev")
	if installed() {
		smallSrc = filepath.Join(rootDir, "share", "aevix", "examples", "quick_start.aev")
	}
	if _, err := os.Stat(smallSrc); err != nil {
		fmt.Println("❌ bench failed: examples/quick_start.aev not found")
		os.Exit(1)
	}
	synth := filepath.Join(buildRoot(), "_bench_synthetic.aev")
	if err := os.MkdirAll(buildRoot(), 0o700); err != nil {
		fmt.Println("❌ bench failed:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(synth, []byte(syntheticBenchSource()), 0o644); err != nil {
		fmt.Println("❌ bench failed:", err)
		os.Exit(1)
	}

	for _, spec := range []struct{ label, src string }{
		{"examples/quick_start.aev", smallSrc},
		{"synthetic (2000 vars)", synth},
	} {
		res, err := benchSource(spec.src, backendExe, semaExe)
		if err != nil {
			fmt.Println("❌ bench failed:", err)
			os.Exit(1)
		}
		fmt.Printf("%-26s %s\n", spec.label, timingLine(res))
		saveBenchRow(spec.label, res)
	}
	if installed() {
		fmt.Println("📈 Baseline saved to", filepath.Join(filepath.Dir(buildRoot()), "benchmarks.md"))
	} else {
		fmt.Println("📈 Baseline saved to notes/benchmarks.md")
	}
}

// makeStages returns the build pipeline stages for a source file.
// CLI compilation logs go to progress; benchmarks use io.Discard.
func makeStages(absSrc, astPath, irPath, objPath, progOut, backendExe, semaExe string, progress io.Writer, profile profileOptions, linkFiles, nativeFlags []string, sosReport bool, llvmStage ...func(io.Writer, string, ...string) error) []stage {
	runLLVM := runLLVMTool
	if len(llvmStage) != 0 {
		runLLVM = llvmStage[0]
	}
	// Optimized IR sits next to the backend output so `aevix clean` removes it.
	optPath := filepath.Join(filepath.Dir(irPath),
		strings.TrimSuffix(filepath.Base(irPath), ".ll")+".opt.ll")
	return []stage{
		{"parse", func() error {
			// The frontend writes ast.json into the build directory.
			return runFrontend(absSrc, astPath, progress)
		}},
		{"sema", func() error {
			// Sema: ast.json -> type/scope/escape diagnostics (validates in place)
			// absSrc labels them with the real filename, not "input.aev".
			return runToolOutput(progress, semaExe, append([]string{astPath, absSrc}, nativeFlags...)...)
		}},
		{"backend", func() error {
			// Backend: ast.json -> LLVM IR on stdout, captured to a file
			return runBackend(backendExe, astPath, irPath, absSrc, sosReport, nativeFlags...)
		}},
		{"opt", func() error {
			args := []string{"-passes=default<O2>", "-S", irPath, "-o", optPath}
			return runLLVM(progress, "opt", profile.optimizeArgs(args)...)
		}},
		{"llc", func() error {
			// llc: optimized IR -> object file
			args := []string{"-filetype=obj"}
			if runtime.GOOS == "linux" {
				args = append(args, "-relocation-model=pic")
			}
			return runLLVM(progress, "llc", append(args, optPath, "-o", objPath)...)
		}},
		{"link", func() error {
			runtimeObj := nativeComponent("runtime.o")
			args := append([]string{objPath, runtimeObj}, linkFiles...)
			if runtime.GOOS == "linux" {
				args = append(args, "-pthread")
			}
			args = append(args, "-lm", "-o", progOut)
			if !profile.generate {
				driver, flags, err := nativeLinker()
				if err != nil {
					return err
				}
				if len(linkFiles) != 0 || len(nativeFlags) != 0 {
					return runProjectLinker(progress, driver, append(flags, args...)...)
				}
				return runToolOutput(progress, driver, append(flags, args...)...)
			}
			return linkInstrumented(progress, args)
		}},
	}
}

func venvPython() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(rootDir, "venv", "Scripts", "python.exe")
	}
	return filepath.Join(rootDir, "venv", "bin", "python")
}

func runFrontend(src, out string, stdout io.Writer) error {
	feExe := nativeComponent("aevix-frontend")
	if installed() {
		std := filepath.Join(rootDir, "libexec", "aevix", "stdlib")
		if info, err := os.Stat(std); err != nil || !info.IsDir() {
			return fmt.Errorf("installed standard library missing: %s (run aevix doctor)", std)
		}
	}
	if _, err := os.Stat(feExe); err != nil {
		if installed() {
			return fmt.Errorf("cannot use installed native frontend %s: %w (run aevix doctor)", feExe, err)
		}
		return fmt.Errorf("cannot use native frontend %s: %w (run python3 bootstrap.py)", feExe, err)
	}
	cmd := exec.Command(feExe, src, "-o", out)
	cmd.Dir = workDir
	cmd.Stdout = stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// runBackend emits LLVM IR for astPath. src, when non-empty, is what codegen
// prints as the source file in its diagnostics.
func runBackend(backendExe, astPath, irPath, src string, sosReport bool, nativeFlags ...string) error {
	args := []string{astPath}
	if src != "" {
		args = append(args, src)
	}
	args = append(args, nativeFlags...)
	cmd := exec.Command(backendExe, args...)
	cmd.Dir = rootDir
	report := "0"
	if sosReport {
		report = "1"
	}
	cmd.Env = append(os.Environ(), "AEVIX_SOS_REPORT="+report)
	var ir []byte
	cmd.Stdout = decodeOut(&ir)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	return os.WriteFile(irPath, ir, 0o644)
}

func runLLVMTool(stdout io.Writer, name string, args ...string) error {
	path, err := findLLVMTool(name)
	if err != nil {
		return err
	}
	return runToolOutput(stdout, path, args...)
}

func findLLVMTool(name string) (string, error) {
	if installed() {
		return bundledLLVMTool(name)
	}
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}

	// Fallback to common LLVM paths for macOS Homebrew
	if runtime.GOOS == "darwin" {
		homebrewPath := filepath.Join("/opt/homebrew/opt/llvm/bin", name)
		if _, err := os.Stat(homebrewPath); err == nil {
			return homebrewPath, nil
		}
	}

	return "", fmt.Errorf("llvm tool %s not found in PATH", name)
}

func runTool(name string, args ...string) error {
	return runToolOutput(os.Stdout, name, args...)
}

func runToolOutput(stdout io.Writer, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = os.Stderr
	cmd.Dir = rootDir
	return cmd.Run()
}

func runToolIn(dir, name string, args ...string) error {
	if dir == "" {
		dir = rootDir
	}
	cmd := exec.Command(name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Dir = dir
	return cmd.Run()
}

type writeBuffer struct{ dst *[]byte }

func decodeOut(b *[]byte) *writeBuffer { return &writeBuffer{dst: b} }

func (w *writeBuffer) Write(p []byte) (int, error) {
	*w.dst = append(*w.dst, p...)
	return len(p), nil
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	// Compiler flags belong before the command; application arguments are opaque.
	args := os.Args[1:]
	if args[0] == "-root" {
		if len(args) < 3 {
			printUsage()
			os.Exit(1)
		}
		rootDir, args = args[1], args[2:]
	}

	if rootDir == "" {
		rootDir = repoRootDir()
	}
	if rootDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			panic(err)
		}
		rootDir = wd
	}
	if wd, err := os.Getwd(); err == nil {
		workDir = wd
	}

	cmd := args[0]
	cmdArgs := args[1:]

	if cmd == "completions" {
		if err := printCompletions(cmdArgs, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	if cmd == "cache" {
		if err := runCompilerCache(cmdArgs, os.Stdout, objectCacheLocation); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	if cmd == "pkg" {
		if err := runPackageManager(rootDir, cmdArgs, os.Stdin, os.Stdout, os.Stderr); err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) && exit.ExitCode() >= 0 {
				os.Exit(exit.ExitCode())
			}
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	if cmd == "--version" || cmd == "version" || cmd == "doctor" {
		if len(cmdArgs) != 0 {
			fmt.Fprintln(os.Stderr, "Usage: aevix", cmd)
			os.Exit(1)
		}
		if cmd != "doctor" {
			fmt.Println("Aevix", releaseVersion)
		} else if err := printDoctor(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if installed() {
		if _, err := readInstallLayout(rootDir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		cache, err := os.UserCacheDir()
		if err != nil || !filepath.IsAbs(cache) {
			fmt.Fprintln(os.Stderr, "Aevix needs an absolute user cache directory; set HOME (or XDG_CACHE_HOME on Linux)")
			os.Exit(1)
		}
		installedBuildDir = filepath.Join(cache, "aevix", "build", releaseVersion)
	}

	switch cmd {
	case "new":
		if err := executeNew(cmdArgs); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "build":
		options, err := parseBuildFlags(cmdArgs)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := executeBuild(options); err != nil {
			fmt.Fprintln(os.Stderr, "❌ Build failed:", err)
			os.Exit(1)
		}
	case "check":
		if executeCheck(cmdArgs) != 0 {
			os.Exit(1)
		}
	case "run":
		options := parseRunFlags(cmdArgs)
		if err := executeRun(options); err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() > 0 {
				os.Exit(exitErr.ExitCode())
			}
			fmt.Fprintln(os.Stderr, "❌ Run failed:", err)
			os.Exit(1)
		}
	case "test":
		if len(cmdArgs) != 0 {
			fmt.Fprintln(os.Stderr, "Usage: aevix test")
			os.Exit(1)
		}
		if err := executeProjectTests(); err != nil {
			fmt.Fprintln(os.Stderr, "❌ Project test failed:", err)
			os.Exit(1)
		}
	case "selftest":
		if installed() {
			fmt.Fprintln(os.Stderr, "aevix selftest is for a source checkout; use aevix test for installed projects")
			os.Exit(1)
		}
		python := venvPython()
		if _, err := os.Stat(python); err != nil {
			fmt.Fprintln(os.Stderr, "venv not found. Please run `python bootstrap.py` first")
			os.Exit(1)
		}
		runner := filepath.Join(rootDir, "tools", "test_runner.py")
		args := []string{runner}
		if len(cmdArgs) == 0 {
			cmdArgs = []string{filepath.Join(rootDir, "frontend", "tests")}
		}
		args = append(args, cmdArgs...)
		if err := runTool(python, args...); err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok {
				os.Exit(exitErr.ExitCode())
			}
			fmt.Fprintln(os.Stderr, "❌ Tests failed:", err)
			os.Exit(1)
		}
	case "bench":
		bench()
	case "clean":
		os.RemoveAll(buildRoot())
		fmt.Println("🧹 Cleaned build artifacts")
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", cmd)
		printUsage()
		os.Exit(1)
	}
}

type buildOptions struct {
	source    string
	stage     string
	output    string
	mode      string
	verbose   bool
	sos       bool
	sosReport bool
	profile   profileOptions
}

func parseBuildFlags(args []string) (buildOptions, error) {
	var options buildOptions
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-v":
			options.verbose = true
		case "--sos":
			options.sos = true
		case "--sos-report":
			options.sos, options.sosReport = true, true
		case "--profile-generate":
			options.profile.generate = true
		case "--profile", "--stage", "--mode", "-o":
			flag := args[i]
			if i+1 == len(args) || strings.HasPrefix(args[i+1], "-") {
				return options, fmt.Errorf("%s requires a value", flag)
			}
			i++
			if flag == "-o" {
				if options.output != "" || args[i] == "" {
					return options, fmt.Errorf("pass -o once with a nonempty path")
				}
				options.output = args[i]
			} else if flag == "--stage" {
				options.stage = args[i]
			} else if flag == "--mode" {
				if options.mode != "" || (args[i] != "debug" && args[i] != "release") {
					return options, fmt.Errorf("pass --mode once with debug or release")
				}
				options.mode = args[i]
			} else {
				path, err := filepath.Abs(args[i])
				if err != nil {
					return options, fmt.Errorf("resolve profile path: %w", err)
				}
				options.profile.use = path
			}
		default:
			if strings.HasPrefix(args[i], "-") {
				return options, fmt.Errorf("unknown build option %q", args[i])
			}
			if options.source != "" {
				return options, fmt.Errorf("build accepts one source file")
			}
			options.source = args[i]
		}
	}
	if options.profile.generate && options.profile.use != "" {
		return options, fmt.Errorf("--profile-generate and --profile cannot be used together")
	}
	if options.sosReport && options.stage != "" {
		return options, fmt.Errorf("--sos-report requires a full build, not --stage")
	}
	if options.mode == "debug" {
		if options.sos || options.profile.generate || options.profile.use != "" || options.stage != "" {
			return options, fmt.Errorf("--mode debug cannot be combined with SOS, PGO, or --stage")
		}
		options.profile.debug = true
	}
	return options, nil
}

type runOptions struct {
	source  string
	verbose bool
	sos     bool
	args    []string
}

func parseRunFlags(args []string) runOptions {
	var options runOptions
	for i, arg := range args {
		switch arg {
		case "--":
			options.args = append(options.args, args[i+1:]...)
			return options
		case "-v":
			options.verbose = true
		case "--sos":
			options.sos = true
		default:
			if options.source == "" {
				options.source = arg
			} else {
				options.args = append(options.args, arg)
			}
		}
	}
	return options
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "Usage: aevix <command> [arguments]")
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, "Commands:")
	fmt.Fprintln(os.Stderr, "  --version | doctor      Show version or check the compiler installation")
	fmt.Fprintln(os.Stderr, "  new <name>               Create a project with source and tests")
	fmt.Fprintln(os.Stderr, "  check [file.aev] [--project] [--format json]   Check a file or manifest entry")
	fmt.Fprintln(os.Stderr, "  build [file.aev] [-o path] [--mode debug|release] [-v] [--stage <name>] [--sos | --sos-report] [--profile-generate | --profile <file>]")
	fmt.Fprintln(os.Stderr, "  run [file.aev] [-v] [-- args...]    Build and run a source file or manifest entry")
	fmt.Fprintln(os.Stderr, "  test                    Build and run tests listed in aevix.toml")
	fmt.Fprintln(os.Stderr, "  selftest [pytest args]  Run the compiler internal test suite")
	fmt.Fprintln(os.Stderr, "  bench                   Time parse/backend/llc/link and save a baseline to notes/benchmarks.md")
	fmt.Fprintln(os.Stderr, "  clean                   Remove generated build artifacts")
	fmt.Fprintln(os.Stderr, "  completions bash|zsh    Print shell completion definitions")
	fmt.Fprintln(os.Stderr, "  cache <command>         Inspect or clean compiled-object cache entries")
	fmt.Fprintln(os.Stderr, "  pkg <command>           Manage dependencies and package cache with the bundled aevix-pm")
}
