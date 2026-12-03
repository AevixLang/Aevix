package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

type diagnostic struct {
	code, file, path, message string
}

func (d diagnostic) Error() string {
	return fmt.Sprintf("%s %s%s: %s", d.code, d.file, d.path, d.message)
}

func issue(code, file, path, message string) error {
	return diagnostic{code: code, file: file, path: path, message: message}
}

type binding struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type record struct {
	Name   string    `json:"name"`
	Fields []binding `json:"fields"`
}

type signature struct {
	Name       string    `json:"name"`
	Parameters []binding `json:"parameters"`
	Result     string    `json:"result"`
}

type contract struct {
	Version  int       `json:"version"`
	Records  []record  `json:"records"`
	Function signature `json:"function"`
}

type call struct {
	Version   int               `json:"interface_version"`
	Arguments []json.RawMessage `json:"arguments"`
}

const maxJSONBytes = 1 << 20

func readJSON(path string, target any) error {
	file, err := os.Open(path)
	if err != nil {
		return issue("E_INPUT", path, "", err.Error())
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxJSONBytes+1))
	if err != nil {
		return issue("E_INPUT", path, "", err.Error())
	}
	if len(data) > maxJSONBytes {
		return issue("E_INPUT", path, "", "JSON input exceeds 1 MiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	_, interfaceDocument := target.(*contract)
	if err := scanValue(decoder, 0, interfaceDocument); err != nil {
		return issue("E_JSON", path, fmt.Sprintf(" byte %d", decoder.InputOffset()+1), err.Error())
	}
	if _, err := decoder.Token(); err != io.EOF {
		return issue("E_JSON", path, fmt.Sprintf(" byte %d", decoder.InputOffset()+1), "expected one JSON document")
	}
	decoder = json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return issue("E_JSON", path, "", err.Error())
	}
	return nil
}

// Reject duplicate fields before typed decoding can silently overwrite them.
func scanValue(decoder *json.Decoder, depth int, interfaceDocument bool) error {
	if depth > 64 {
		return fmt.Errorf("JSON nesting exceeds 64 levels")
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, composite := token.(json.Delim)
	if !composite {
		return nil
	}
	keys := make(map[string]bool)
	for decoder.More() {
		if delimiter == '{' {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key := keyToken.(string)
			normalized := key
			// Typed JSON members are matched case-insensitively by the Go decoder.
			if depth == 0 || interfaceDocument {
				if !identifier.MatchString(key) {
					return fmt.Errorf("invalid document key %q", key)
				}
				normalized = strings.ToLower(key)
			}
			if keys[normalized] {
				return fmt.Errorf("duplicate key %q", key)
			}
			keys[normalized] = true
		}
		if err := scanValue(decoder, depth+1, interfaceDocument); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z_0-9]*$`)
var keywords = strings.Fields("func let hot print if else while for in return break continue struct enum new import as epoch ref match case default true false int float bool string i8 i16 i32 i64 u8 u16 u32 u64 f32 f64")

func validIdentifier(name string) bool {
	if !identifier.MatchString(name) {
		return false
	}
	for _, keyword := range keywords {
		if keyword == name {
			return false
		}
	}
	return true
}

func integerWidth(name string) (width int, signed bool) {
	switch name {
	case "i8", "i16", "i32", "i64", "u8", "u16", "u32", "u64":
		width, _ = strconv.Atoi(name[1:])
		return width, name[0] == 'i'
	default:
		return 0, false
	}
}

func scalar(name string) bool {
	width, _ := integerWidth(name)
	return name == "bool" || width != 0
}

func (c contract) validate(file string) (map[string]record, error) {
	if c.Version != 1 {
		return nil, issue("E_VERSION", file, "#/version", "expected interface version 1")
	}
	records := make(map[string]record)
	for i, r := range c.Records {
		path := fmt.Sprintf("#/records/%d", i)
		_, exists := records[r.Name]
		if !validIdentifier(r.Name) || exists {
			return nil, issue("E_CONTRACT", file, path+"/name", "expected a unique Aevix identifier")
		}
		if len(r.Fields) == 0 {
			return nil, issue("E_CONTRACT", file, path+"/fields", "expected at least one field")
		}
		err := validateBindings(r.Fields, file, path+"/fields", scalar)
		if err != nil {
			return nil, err
		}
		records[r.Name] = r
	}
	accepted := func(name string) bool {
		_, exists := records[name]
		return exists || scalar(name)
	}
	if !validIdentifier(c.Function.Name) {
		return nil, issue("E_CONTRACT", file, "#/function/name", "expected an Aevix identifier")
	}
	if c.Function.Parameters == nil {
		return nil, issue("E_CONTRACT", file, "#/function/parameters", "expected an array of parameters")
	}
	if err := validateBindings(c.Function.Parameters, file, "#/function/parameters", accepted); err != nil {
		return nil, err
	}
	if !accepted(c.Function.Result) {
		return nil, issue("E_TYPE", file, "#/function/result", "unsupported result type")
	}
	return records, nil
}

func validateBindings(bindings []binding, file, path string, accepted func(string) bool) error {
	seen := make(map[string]bool)
	for i, binding := range bindings {
		field := fmt.Sprintf("%s/%d", path, i)
		if !validIdentifier(binding.Name) || seen[binding.Name] {
			return issue("E_CONTRACT", file, field+"/name", "expected a unique Aevix identifier")
		}
		if !accepted(binding.Type) {
			return issue("E_TYPE", file, field+"/type", "unsupported boundary type")
		}
		seen[binding.Name] = true
	}
	return nil
}
