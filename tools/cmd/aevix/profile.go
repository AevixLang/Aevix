package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type profileOptions struct {
	generate bool
	debug    bool
	use      string
}

func (profile profileOptions) optimizeArgs(args []string) []string {
	if profile.debug {
		for i, arg := range args {
			if arg == "-passes=default<O2>" {
				args[i] = "-passes=default<O0>"
				break
			}
		}
	}
	if profile.generate {
		return append(args, "-pgo-kind=pgo-instr-gen-pipeline")
	}
	if profile.use != "" {
		return append(args, "-pgo-kind=pgo-instr-use-pipeline", "-profile-file="+profile.use)
	}
	return args
}

func linkInstrumented(stdout io.Writer, args []string) error {
	if installed() {
		driver, flags, err := nativeLinker()
		if err != nil {
			return err
		}
		flags = append(flags, "-fprofile-generate")
		return runToolOutput(stdout, driver, append(flags, args...)...)
	}
	// The profile runtime must match the LLVM version that produced the counters.
	opt, err := findLLVMTool("opt")
	if err != nil {
		return err
	}
	resolvedOpt, err := filepath.EvalSymlinks(opt)
	if err != nil {
		return fmt.Errorf("resolve LLVM installation: %w", err)
	}
	clangName := "clang"
	if runtime.GOOS == "windows" {
		clangName += ".exe"
	}
	clang := filepath.Join(filepath.Dir(resolvedOpt), clangName)
	if _, err := os.Stat(clang); err != nil {
		return fmt.Errorf("profiling requires clang next to opt: %w", err)
	}
	args = append([]string{"-fprofile-generate"}, args...)
	if runtime.GOOS == "darwin" {
		sdk := os.Getenv("SDKROOT")
		if sdk == "" {
			path, err := exec.Command("xcrun", "--show-sdk-path").Output()
			if err != nil {
				return fmt.Errorf("locate macOS SDK: %w", err)
			}
			sdk = strings.TrimSpace(string(path))
		}
		args = append([]string{"-isysroot", sdk}, args...)
	}
	return runToolOutput(stdout, clang, args...)
}
