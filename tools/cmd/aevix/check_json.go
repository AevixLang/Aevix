package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

func executeCheck(args []string) int {
	var source, format string
	projectContext := false
	var argErr error
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--format" && i+1 < len(args) && format == "":
			i++
			format = args[i]
			if format != "json" && format != "text" {
				argErr = fmt.Errorf("unknown check format %q", format)
			}
		case args[i] == "--project" && !projectContext:
			projectContext = true
		case strings.HasPrefix(args[i], "-") || source != "":
			argErr = fmt.Errorf("usage: aevix check [file.aev] [--project] [--format json|text]")
		default:
			source = args[i]
		}
	}
	path, err := "", argErr
	var signatures map[string]nativeSignature
	if err == nil {
		path, signatures, err = resolveCheckSource(source, projectContext)
	}
	if format != "json" {
		if err == nil {
			err = checkSource(path, signatures)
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
		diagnostics, code = machineCheck(path, signatures)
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

func machineCheck(source string, signatures map[string]nativeSignature) ([]checkDiagnostic, int) {
	dir, err := os.MkdirTemp("", "aevix-check-")
	if err != nil {
		return []checkDiagnostic{{Code: "AEVIX_TOOL", Severity: "error", Message: err.Error()}}, 1
	}
	defer os.RemoveAll(dir)
	flags, err := writeNativeSignatures(dir, signatures)
	if err != nil {
		return []checkDiagnostic{{Code: "AEVIX_TOOL", Severity: "error", Message: err.Error()}}, 1
	}
	astPath := filepath.Join(dir, "ast.json")
	stages := []struct {
		name, dir string
		args      []string
	}{
		{"aevix-frontend", workDir, []string{source, "-o", astPath}},
		{"aevix-sema", rootDir, append([]string{astPath, source, "--json-diagnostics"}, flags...)},
	}
	var diagnostics []checkDiagnostic
	for n, stage := range stages {
		cmd := exec.Command(nativeComponent(stage.name), stage.args...)
		cmd.Dir = stage.dir
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		switch {
		case n == 0 && err != nil && stderr.Len() != 0:
			diagnostics = append(diagnostics, frontendDiagnostic(stderr.String()))
		case n == 1 && stderr.Len() != 0:
			if parsed, ok := decodeSemaDiagnostics(stderr.Bytes()); ok {
				diagnostics = append(diagnostics, parsed...)
			} else {
				// Do not guess file provenance from an old semantic executable.
				diagnostics = append(diagnostics, semaDiagnostics(stderr.String(), false)...)
			}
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
	line, body, _ := strings.Cut(strings.TrimSpace(out), "\n")
	d := checkDiagnostic{Code: "AEVIX_PARSE", Severity: "error", Message: strings.TrimPrefix(line, "Parse error: ")}
	if strings.HasPrefix(line, "Import error: ") {
		d.Code, d.Message = "AEVIX_IMPORT", strings.TrimPrefix(line, "Import error: ")
		location, _, _ := strings.Cut(body, "\n")
		if m := semaLocation.FindStringSubmatch(strings.TrimSuffix(location, "\r")); len(m) != 0 {
			setCheckLocation(&d, m[1], m[2], m[3])
		}
	}
	if m := parseLocation.FindStringSubmatch(line); len(m) != 0 {
		d.Message = m[2]
		setCheckLocation(&d, m[1], m[3], m[4])
	}
	return d
}

// decodeSemaDiagnostics consumes the private native semantic channel. The
// public check report continues to expose schema 1 and UTF-8 byte columns.
func decodeSemaDiagnostics(out []byte) ([]checkDiagnostic, bool) {
	var report struct {
		Diagnostics *[]struct {
			Severity string
			Message  string
			Source   string
			Line     int
			Column   int
		}
	}
	if err := json.Unmarshal(out, &report); err != nil || report.Diagnostics == nil {
		return nil, false
	}
	var result []checkDiagnostic
	for _, row := range *report.Diagnostics {
		d := checkDiagnostic{Code: "AEVIX_SEMA", Severity: row.Severity, Message: row.Message}
		if row.Line > 0 && row.Column > 0 && filepath.IsAbs(row.Source) {
			p := checkPosition{row.Line, row.Column}
			d.Source, d.Range = row.Source, &checkRange{Start: p, End: p}
		}
		result = append(result, d)
	}
	return result, true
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
