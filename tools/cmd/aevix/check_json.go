package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

type checkPosition struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

type checkRange struct {
	Start checkPosition `json:"start"`
	End   checkPosition `json:"end"`
}

type checkDiagnostic struct {
	Code     string      `json:"code"`
	Severity string      `json:"severity"`
	Message  string      `json:"message"`
	Source   string      `json:"source,omitempty"`
	Range    *checkRange `json:"range,omitempty"`
}

type checkReport struct {
	SchemaVersion  int               `json:"schema_version"`
	ColumnEncoding string            `json:"column_encoding"`
	Diagnostics    []checkDiagnostic `json:"diagnostics"`
}

func checkNativeComponent(name string) string {
	path := filepath.Join(rootDir, "backend", "build", name)
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	return path
}

func executeCheck(args []string) int {
	var source, format string
	var argErr error
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--format" && i+1 < len(args) && format == "":
			i++
			format = args[i]
			if format != "json" && format != "text" {
				argErr = fmt.Errorf("unknown check format %q", format)
			}
		case strings.HasPrefix(args[i], "-") || source != "":
			argErr = fmt.Errorf("usage: aevix check [file.aev] [--format json|text]")
		default:
			source = args[i]
		}
	}
	path, err := "", argErr
	if err == nil {
		path, err = resolveCheckSource(source)
	}
	if format != "json" {
		if err == nil {
			err = checkSource(path)
		}
		if err == nil {
			return 0
		}
		fmt.Fprintln(os.Stderr, "Check failed:", err)
		return 1
	}
	var diagnostics []checkDiagnostic
	code := 0
	if err != nil {
		diagnostics = []checkDiagnostic{{Code: "AEVIX_CHECK_INPUT", Severity: "error", Message: err.Error()}}
		code = 1
	} else {
		diagnostics, code = machineCheck(path)
	}
	if diagnostics == nil {
		diagnostics = []checkDiagnostic{}
	}
	if err := json.NewEncoder(os.Stdout).Encode(checkReport{1, "utf-8-bytes", diagnostics}); err != nil {
		fmt.Fprintln(os.Stderr, "Check failed:", err)
		return 1
	}
	return code
}

func machineCheck(source string) ([]checkDiagnostic, int) {
	dir, err := os.MkdirTemp("", "aevix-check-")
	if err != nil {
		return []checkDiagnostic{{Code: "AEVIX_TOOL", Severity: "error", Message: err.Error()}}, 1
	}
	defer os.RemoveAll(dir)
	astPath := filepath.Join(dir, "ast.json")
	stages := []struct {
		name, dir string
		args      []string
	}{
		{"aevix-frontend", workDir, []string{source, "-o", astPath}},
		{"aevix-sema", rootDir, []string{astPath, source}},
	}
	var diagnostics []checkDiagnostic
	for n, stage := range stages {
		cmd := exec.Command(checkNativeComponent(stage.name), stage.args...)
		cmd.Dir = stage.dir
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		switch {
		case n == 0 && err != nil && stderr.Len() != 0:
			diagnostics = append(diagnostics, frontendDiagnostic(stderr.String()))
		case n == 1 && stderr.Len() != 0:
			content, readErr := os.ReadFile(source)
			// Imported semantic AST nodes do not retain their source path.
			// Err on the side of hiding an uncertain position, never attributing it to the entry file.
			trustLocation := readErr == nil && !bytes.Contains(content, []byte("import"))
			diagnostics = append(diagnostics, semaDiagnostics(stderr.String(), trustLocation)...)
		case err != nil:
			diagnostics = append(diagnostics, checkDiagnostic{Code: "AEVIX_TOOL", Severity: "error", Message: stage.name + ": " + err.Error()})
		}
		if err != nil {
			return diagnostics, 1
		}
	}
	return diagnostics, 0
}

var parseLocation = regexp.MustCompile(`^Parse error: (.+?): (.+) at line ([0-9]+), column ([0-9]+)$`)
var semaLocation = regexp.MustCompile(`^  --> (.+):([0-9]+):([0-9]+)$`)

func frontendDiagnostic(out string) checkDiagnostic {
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	d := checkDiagnostic{Code: "AEVIX_PARSE", Severity: "error", Message: strings.TrimPrefix(line, "Parse error: ")}
	if strings.HasPrefix(line, "Import error: ") {
		d.Code, d.Message = "AEVIX_IMPORT", strings.TrimPrefix(line, "Import error: ")
	}
	if m := parseLocation.FindStringSubmatch(line); len(m) != 0 {
		d.Message = m[2]
		setCheckLocation(&d, m[1], m[3], m[4])
	}
	return d
}

func semaDiagnostics(output string, trustLocation bool) []checkDiagnostic {
	var items []checkDiagnostic
	for _, line := range strings.Split(strings.TrimRight(output, "\r\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "  --> ") && len(items) != 0:
			if trustLocation {
				if m := semaLocation.FindStringSubmatch(line); len(m) != 0 {
					setCheckLocation(&items[len(items)-1], m[1], m[2], m[3])
				}
			}
		default:
			level, message, ok := strings.Cut(line, ": ")
			if !ok || (level != "error" && level != "warning" && level != "note") {
				level, message = "error", line
			}
			items = append(items, checkDiagnostic{Code: "AEVIX_SEMA", Severity: level, Message: message})
		}
	}
	return items
}

func setCheckLocation(d *checkDiagnostic, path, lineText, colText string) {
	line, lineErr := strconv.Atoi(lineText)
	col, colErr := strconv.Atoi(colText)
	if lineErr != nil || colErr != nil || line < 1 || col < 1 || !filepath.IsAbs(path) {
		return
	}
	p := checkPosition{Line: line, Column: col}
	d.Source = path
	// Native diagnostics record a point, not a token span.
	d.Range = &checkRange{Start: p, End: p}
}
