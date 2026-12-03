package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type nativeLiteral struct {
	Kind       string            `json:"type"`
	Value      json.RawMessage   `json:"value"`
	Arguments  []json.RawMessage `json:"args"`
	FieldNames []string          `json:"field_names"`
}

func recoverValue(raw json.RawMessage) (json.RawMessage, bool) {
	var literal nativeLiteral
	if err := json.Unmarshal(raw, &literal); err != nil {
		return nil, false
	}
	switch literal.Kind {
	case "Number", "Bool":
		return literal.Value, true
	case "Neg":
		var inner nativeLiteral
		if err := json.Unmarshal(literal.Value, &inner); err != nil || inner.Kind != "Number" {
			return nil, false
		}
		return json.RawMessage("-" + string(inner.Value)), true
	case "StructLiteral":
		if len(literal.FieldNames) != len(literal.Arguments) {
			return nil, false
		}
		fields := make(map[string]json.RawMessage, len(literal.FieldNames))
		for i, name := range literal.FieldNames {
			value, ok := recoverValue(literal.Arguments[i])
			if !ok {
				return nil, false
			}
			fields[name] = value
		}
		value, err := json.Marshal(fields)
		return value, err == nil
	default:
		return nil, false
	}
}

func recoverCall(frontend, file, astFile, module string, c contract, records map[string]record) (call, error) {
	input := call{Version: c.Version, Arguments: make([]json.RawMessage, len(c.Function.Parameters))}
	source, err := os.ReadFile(file)
	if err != nil {
		return input, issue("E_INPUT", file, "", err.Error())
	}
	body, err := readNativeAST(frontend, file, astFile)
	if err != nil {
		return input, err
	}
	mismatch := issue("E_NOT_GENERATED", file, "", "expected the exact canonical Aevix emitted for this interface and module")
	if len(body) <= len(input.Arguments) {
		return input, mismatch
	}
	for i := range input.Arguments {
		decl := body[i+1]
		value, ok := recoverValue(decl.Value)
		if decl.Kind != "Let" || decl.Name != fmt.Sprintf("argument_%d", i) || !ok {
			return input, mismatch
		}
		input.Arguments[i] = value
	}

	// Re-render to check the complete program, including the import, call and outputs.
	// This prevents recovery from silently dropping edits with different behavior.
	canonical, err := translate(c, input, file, module, records)
	if err != nil || canonical != strings.ReplaceAll(string(source), "\r\n", "\n") {
		return input, mismatch
	}
	return input, nil
}
