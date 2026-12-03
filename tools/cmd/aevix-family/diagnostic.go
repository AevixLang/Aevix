package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

type diagnostic struct {
	SchemaVersion int    `json:"schema_version"`
	Code          string `json:"code"`
	Message       string `json:"message"`
	File          string `json:"file,omitempty"`
	Pointer       string `json:"pointer,omitempty"`
	ByteOffset    int64  `json:"byte_offset,omitempty"`
	Line          int    `json:"line,omitempty"`
	Column        int    `json:"column,omitempty"`
}

func (d diagnostic) Error() string {
	location := d.File + d.Pointer
	switch {
	case d.ByteOffset != 0:
		location += fmt.Sprintf(" byte %d", d.ByteOffset)
	case d.Line != 0 && d.Column != 0:
		location += fmt.Sprintf(":%d:%d", d.Line, d.Column)
	}
	if location == "" {
		return d.Code + ": " + d.Message
	}
	return d.Code + " " + location + ": " + d.Message
}

func issue(code, file, pointer, message string) diagnostic {
	return diagnostic{SchemaVersion: 1, Code: code, File: file, Pointer: pointer, Message: message}
}

func byteIssue(code, file string, offset int64, message string) diagnostic {
	d := issue(code, file, "", message)
	d.ByteOffset = offset
	return d
}

func sourceIssue(code, file string, line, column int, message string) diagnostic {
	d := issue(code, file, "", message)
	if line > 0 && column > 0 {
		d.Line, d.Column = line, column
	}
	return d
}

func jsonErrorOffset(err error, fallback int64) int64 {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) && syntax.Offset > 0 {
		return syntax.Offset
	}
	return fallback
}

func childIssue(module string, err error, output *bytes.Buffer) diagnostic {
	message := err.Error()
	if detail := strings.TrimSpace(output.String()); detail != "" {
		message += ": " + detail
	}
	return issue("E_AEVIX", module, "", message)
}

func writeDiagnostic(stderr io.Writer, err error, asJSON bool) {
	if !asJSON {
		fmt.Fprintln(stderr, err)
		return
	}
	var d diagnostic
	if !errors.As(err, &d) {
		d = issue("E_IO", "", "", err.Error())
	}
	json.NewEncoder(stderr).Encode(d)
}
