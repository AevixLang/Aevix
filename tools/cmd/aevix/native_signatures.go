package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const maxNativeSignatures = 64

type nativeBuildInputs struct {
	linkFiles  []string
	signatures map[string]nativeSignature
}

type nativeSignature struct {
	Params []string `json:"params"`
	Result string   `json:"result"`
}

var nativeSymbol = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_]{0,62}$")

func isNativeScalar(name string) bool {
	switch name {
	case "i32", "u32", "i64", "u64", "f32", "f64":
		return true
	default:
		return false
	}
}

// Native signatures are metadata, not extra source text or linker arguments.
func parseNativeSignature(symbol, value string) (nativeSignature, error) {
	out := nativeSignature{Params: []string{}}
	if !nativeSymbol.MatchString(symbol) || symbol == "main" || strings.HasPrefix(symbol, "aevix_") {
		return out, fmt.Errorf("unsupported native symbol %q", symbol)
	}
	var text string
	if !strings.HasPrefix(value, "\"") || json.Unmarshal([]byte(value), &text) != nil {
		return out, fmt.Errorf("native signature %q must be double-quoted, e.g. \"i64(i32, f64)\"", symbol)
	}
	prefix, rest, ok := strings.Cut(strings.TrimSpace(text), "(")
	if !ok || !strings.HasSuffix(rest, ")") {
		return out, fmt.Errorf("native signature %q must use result(params) form", symbol)
	}
	out.Result = strings.TrimSpace(prefix)
	if out.Result != "void" && !isNativeScalar(out.Result) {
		return out, fmt.Errorf("unsupported native result type %q for %s", out.Result, symbol)
	}
	spec := strings.TrimSpace(strings.TrimSuffix(rest, ")"))
	if spec == "" {
		return out, nil
	}
	params := strings.Split(spec, ",")
	if len(params) > 16 {
		return out, fmt.Errorf("native signature %q exceeds 16 parameters", symbol)
	}
	for i, v := range params {
		param := strings.TrimSpace(v)
		if !isNativeScalar(param) {
			return out, fmt.Errorf("unsupported native type %q for %s argument %d", param, symbol, i+1)
		}
		out.Params = append(out.Params, param)
	}
	return out, nil
}

func writeNativeSignatures(dir string, signatures map[string]nativeSignature) ([]string, error) {
	if len(signatures) == 0 {
		return nil, nil
	}
	data, err := json.Marshal(signatures)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "native-signatures.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return nil, err
	}
	return []string{"--native-signatures", path}, nil
}
