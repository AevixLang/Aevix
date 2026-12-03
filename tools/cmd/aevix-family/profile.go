package main

import (
	"encoding/json"
	"io"
)

func formatProfile(stdout io.Writer, file string, c contract, records map[string]record) error {
	var input call
	if err := readJSON(file, &input); err != nil {
		return err
	}
	values, err := prepareCall(c, input, file, records)
	if err != nil {
		return err
	}
	input.Arguments = make([]json.RawMessage, len(values))
	for i, value := range values {
		input.Arguments[i] = value.json
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(input)
}
