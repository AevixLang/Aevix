package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// releaseVersion is set at build time for packaged distributions.
var releaseVersion = "development"

type installLayout struct {
	Schema  int    `json:"schema"`
	Version string `json:"version"`
	Target  string `json:"target"`
}

func executableRoot(exe string) string {
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)
	if filepath.Base(dir) == "bin" && installedAt(filepath.Dir(dir)) {
		return filepath.Dir(dir)
	}
	return dir
}

func layoutPath(root string) string {
	return filepath.Join(root, "share", "aevix", "install.json")
}

func installedAt(root string) bool {
	_, err := os.Lstat(layoutPath(root))
	// Fail closed in installation mode if the marker exists but is unreadable.
	return !errors.Is(err, os.ErrNotExist)
}

func installed() bool {
	return installedAt(rootDir)
}

func readInstallLayout(root string) (installLayout, error) {
	var manifest installLayout
	p := layoutPath(root)
	info, err := os.Stat(p)
	if err != nil {
		return manifest, fmt.Errorf("read installation manifest: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return manifest, fmt.Errorf("invalid installation manifest: %s", p)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return manifest, fmt.Errorf("read installation manifest: %w", err)
	}
	if err := json.Unmarshal(b, &manifest); err != nil {
		return manifest, fmt.Errorf("decode installation manifest: %w", err)
	}
	if manifest.Schema != 1 || manifest.Version == "" || manifest.Version != releaseVersion || manifest.Target != runtime.GOOS+"-"+runtime.GOARCH {
		return manifest, fmt.Errorf("installation manifest does not match this Aevix binary: %s", p)
	}
	return manifest, nil
}

func nativeComponent(name string) string {
	if runtime.GOOS == "windows" && name != "runtime.o" {
		name += ".exe"
	}
	return componentPath(rootDir, name)
}

func componentPath(root, name string) string {
	if installedAt(root) {
		return filepath.Join(root, "libexec", "aevix", name)
	}
	return filepath.Join(root, "backend", "build", name)
}

func bundledLLVMTool(name string) (string, error) {
	if _, err := readInstallLayout(rootDir); err != nil {
		return "", err
	}
	p := filepath.Join(rootDir, "libexec", "aevix", "llvm", "bin", name)
	if !isExecutable(p) {
		return "", fmt.Errorf("bundled LLVM tool %s is missing or not executable: %s", name, p)
	}
	return p, nil
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}

func macSDK() (string, error) {
	if sdk := os.Getenv("SDKROOT"); filepath.IsAbs(sdk) {
		if f, err := os.Stat(filepath.Join(sdk, "usr", "lib", "libSystem.tbd")); err == nil && f.Mode().IsRegular() {
			return sdk, nil
		}
	}
	out, err := exec.Command("/usr/bin/xcrun", "--sdk", "macosx", "--show-sdk-path").Output()
	if err != nil {
		return "", fmt.Errorf("macOS SDK required: select Apple Command Line Tools or Xcode (xcrun: %w)", err)
	}
	sdk := strings.TrimSpace(string(out))
	if !filepath.IsAbs(sdk) {
		return "", fmt.Errorf("xcrun did not return an absolute macOS SDK path")
	}
	if f, err := os.Stat(filepath.Join(sdk, "usr", "lib", "libSystem.tbd")); err != nil || !f.Mode().IsRegular() {
		return "", fmt.Errorf("macOS SDK missing libSystem.tbd: %s", sdk)
	}
	return sdk, nil
}

func nativeLinker() (string, []string, error) {
	if !installed() {
		return "clang", nil, nil
	}
	path, err := bundledLLVMTool("clang")
	if err != nil {
		return "", nil, err
	}
	if runtime.GOOS == "darwin" {
		sdk, err := macSDK()
		if err != nil {
			return "", nil, err
		}
		linker := filepath.Join(filepath.Dir(path), "ld64.lld")
		if isExecutable(linker) {
			return path, []string{"-isysroot", sdk, "--ld-path=" + linker}, nil
		}
		found, err := exec.Command("/usr/bin/xcrun", "--sdk", "macosx", "--find", "ld").Output()
		linker = strings.TrimSpace(string(found))
		if err != nil || !filepath.IsAbs(linker) || !isExecutable(linker) {
			return "", nil, fmt.Errorf("Apple linker required: install or select Apple Command Line Tools or Xcode")
		}
		return path, []string{"-isysroot", sdk, "--ld-path=" + linker}, nil
	}
	if runtime.GOOS == "linux" {
		linker := filepath.Join(filepath.Dir(path), "ld.lld")
		if isExecutable(linker) {
			return path, []string{"--ld-path=" + linker}, nil
		}
	}
	return path, nil, nil
}

func printDoctor() error {
	fmt.Printf("Aevix %s (%s/%s)\n", releaseVersion, runtime.GOOS, runtime.GOARCH)
	mode := "source checkout"
	if installed() {
		mode = "installed"
		if _, err := readInstallLayout(rootDir); err != nil {
			return err
		}
	}
	fmt.Printf("Mode: %s\nRoot: %s\n", mode, rootDir)
	for _, name := range []string{"aevix-frontend", "aevix-sema", "aevix-backend", "runtime.o"} {
		p := nativeComponent(name)
		f, err := os.Stat(p)
		if err != nil || !f.Mode().IsRegular() || name != "runtime.o" && !isExecutable(p) {
			return fmt.Errorf("compiler component %s is missing or unusable: %s", name, p)
		}
		fmt.Printf("%s: %s\n", name, p)
	}
	stdlib := filepath.Join(rootDir, "stdlib")
	if installed() {
		stdlib = filepath.Join(rootDir, "libexec", "aevix", "stdlib")
	}
	if info, err := os.Stat(stdlib); err != nil || !info.IsDir() {
		return fmt.Errorf("standard library missing: %s", stdlib)
	}
	fmt.Printf("stdlib: %s\n", stdlib)
	for _, name := range []string{"opt", "llc"} {
		p, err := findLLVMTool(name)
		if err != nil {
			return err
		}
		fmt.Printf("%s: %s\n", name, p)
	}
	linker, args, err := nativeLinker()
	if err != nil {
		return err
	}
	if p, err := exec.LookPath(linker); err == nil {
		linker = p
	} else {
		return fmt.Errorf("link driver %s: %w", linker, err)
	}
	fmt.Printf("link driver: %s", linker)
	for i, a := range args {
		if a == "-isysroot" && i+1 < len(args) {
			fmt.Printf(" (SDK: %s)", args[i+1])
		}
	}
	fmt.Println()
	return nil
}
