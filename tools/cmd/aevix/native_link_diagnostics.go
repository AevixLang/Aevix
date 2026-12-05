package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

const linkDiagnosticLimit = 64 << 10

// Mirror linker output unchanged and keep only a bounded prefix for hints.
type linkDiagnosticPrefix struct{ data []byte }

func (p *linkDiagnosticPrefix) Write(data []byte) (int, error) {
	n := min(len(data), linkDiagnosticLimit-len(p.data))
	p.data = append(p.data, data[:n]...)
	return len(data), nil
}

func nativeLinkHint(stderr string) string {
	lower := strings.ToLower(stderr)
	switch {
	case strings.Contains(lower, "undefined symbols for architecture"),
		strings.Contains(lower, "undefined reference to"),
		strings.Contains(lower, "undefined symbol:"):
		return "unresolved native symbol; check the linker output and verify the C export, archive order, and [build].link_files"
	case strings.Contains(lower, "library not found"),
		strings.Contains(lower, "cannot find -l"),
		strings.Contains(lower, "unable to find library"):
		return "native linker could not find a library; check the linker output for the library name"
	default:
		return ""
	}
}

func runProjectLinker(stdout io.Writer, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = rootDir
	cmd.Stdin, cmd.Stdout = os.Stdin, stdout
	var prefix linkDiagnosticPrefix
	cmd.Stderr = io.MultiWriter(os.Stderr, &prefix)
	if err := cmd.Run(); err != nil {
		if hint := nativeLinkHint(string(prefix.data)); hint != "" {
			return fmt.Errorf("%s: %w", hint, err)
		}
		return err
	}
	return nil
}
