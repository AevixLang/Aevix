package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const maxBorrowedBytes = 4096
const maxBorrowedModule = 32 * 1024
const borrowedPrefix = "family_buffer_"
const borrowedIntro = "epoch {\n    let argument_0: u8[] = ["

func (c contract) validateBorrowed(file string) error {
	f := c.Function
	if len(c.Records) != 0 {
		return issue("E_CONTRACT", file, "#/records", "borrowed byte interfaces cannot declare records")
	}
	if !validIdentifier(f.Name) || !strings.HasPrefix(f.Name, borrowedPrefix) || f.Name == borrowedPrefix {
		return issue("E_CONTRACT", file, "#/function/name", "expected a function name starting with family_buffer_")
	}
	if len(f.Parameters) != 1 {
		return issue("E_CONTRACT", file, "#/function/parameters", "expected one borrowed byte parameter")
	}
	p := f.Parameters[0]
	if !validIdentifier(p.Name) || p.Name == "len" || p.Name == "to_i64" || p.Name == f.Name {
		return issue("E_CONTRACT", file, "#/function/parameters/0/name", "invalid borrowed parameter name")
	}
	if p.Type != "u8[]" {
		return issue("E_TYPE", file, "#/function/parameters/0/type", "expected u8[]")
	}
	var mode string
	if json.Unmarshal(p.Mode, &mode) != nil || mode != "borrowed_readonly" {
		return issue("E_CONTRACT", file, "#/function/parameters/0/mode", "expected borrowed_readonly")
	}
	if f.Result != "i64" {
		return issue("E_TYPE", file, "#/function/result", "expected i64")
	}
	return nil
}

func prepareBorrowed(raw json.RawMessage, file string) (argumentValue, error) {
	const path = "#/arguments/0"
	var bytes []json.RawMessage
	if json.Unmarshal(raw, &bytes) != nil || bytes == nil {
		return argumentValue{}, issue("E_TYPE", file, path, "expected a JSON array of bytes")
	}
	if len(bytes) > maxBorrowedBytes {
		return argumentValue{}, issue("E_TYPE", file, path, "expected at most 4096 bytes")
	}
	values := make([]string, len(bytes))
	for i, b := range bytes {
		value, err := renderScalar(b, "u8", file, fmt.Sprintf("%s/%d", path, i))
		if err != nil {
			return argumentValue{}, err
		}
		bytes[i], values[i] = json.RawMessage(value), "to_u8("+value+")"
	}
	canonical, err := json.Marshal(bytes)
	return argumentValue{"[" + strings.Join(values, ", ") + "]", canonical}, err
}

func limitedSource(file string, limit int) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", issue("E_INPUT", file, "", err.Error())
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return "", issue("E_INPUT", file, "", err.Error())
	}
	if len(data) > limit || !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return "", issue("E_INPUT", file, "", "expected bounded UTF-8 source without NUL")
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n"), nil
}

// Validate and embed the same private snapshot, not an import of the mutable
// input path. Only LF normalization and a final separator are introduced.
func verifyBorrowedModule(frontend, module, dir string, c contract) (string, error) {
	source, err := limitedSource(module, maxBorrowedModule)
	if err != nil {
		return "", err
	}
	snapshot := filepath.Join(dir, "borrowed-module.aev")
	if err := os.WriteFile(snapshot, []byte(source), 0o600); err != nil {
		return "", issue("E_IO", module, "", err.Error())
	}
	body, err := readNativeAST(frontend, snapshot, filepath.Join(dir, "borrowed-module.json"))
	if err != nil {
		return "", issue("E_NATIVE_PARSE", module, "", err.Error())
	}
	if len(body) != 1 || body[0].Kind != "FuncDecl" {
		return "", issue("E_BORROW", module, "", "expected one function and no imports, globals or helpers")
	}
	f := body[0]
	if f.Name != c.Function.Name || f.Result != "i64" || !sameBindings(f.Parameters, c.Function.Parameters) {
		return "", sourceIssue("E_BORROW", module, f.Line, f.Column, "borrowed function signature differs from the interface")
	}
	if err := verifyBorrowedBody(f.Body, f.Parameters[0].Name, f.Name, module); err != nil {
		return "", err
	}
	return source, nil
}

func emitBorrowed(c contract, module string, value argumentValue) string {
	return fmt.Sprintf("%s\nepoch {\n    let argument_0: u8[] = %s;\n    let result: i64 = %s(argument_0);\n    print result;\n}\n",
		module, value.source, c.Function.Name)
}

// Read only the literal values that the generator can produce. Then require
// byte-for-byte regeneration of the whole module and its bridge.
func recoverBorrowed(c contract, module, file string) (call, error) {
	mismatch := issue("E_NOT_GENERATED", file, "", "expected the exact canonical borrowed bridge for this interface and module")
	source, err := limitedSource(file, maxBorrowedModule+maxBorrowedBytes*12+1024)
	if err != nil {
		return call{}, err
	}
	remainder, ok := strings.CutPrefix(source, module+"\n"+borrowedIntro)
	list, _, found := strings.Cut(remainder, "];\n")
	if !ok || !found {
		return call{}, mismatch
	}
	values := []string{}
	if list != "" {
		for _, part := range strings.Split(list, ", ") {
			value, start := strings.CutPrefix(part, "to_u8(")
			value, end := strings.CutSuffix(value, ")")
			if !start || !end {
				return call{}, mismatch
			}
			values = append(values, value)
		}
	}
	raw := json.RawMessage("[" + strings.Join(values, ",") + "]")
	value, err := prepareBorrowed(raw, file)
	if err != nil || emitBorrowed(c, module, value) != source {
		return call{}, mismatch
	}
	return call{Version: c.Version, Arguments: []json.RawMessage{value.json}}, nil
}
