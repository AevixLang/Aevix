package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixedWidthInputs(t *testing.T) {
	for _, test := range []struct {
		kind, input string
		valid       bool
	}{
		{"u64", "18446744073709551615", true},
		{"u64", "18446744073709551616", false},
		{"i64", "-9223372036854775808", true},
		{"i64", "-9223372036854775809", false},
		{"i8", "128", false},
		{"u16", "-1", false},
		{"i32", "1e3", false},
		{"bool", "true", true},
		{"bool", "null", false},
		{"bool", "1", false},
	} {
		t.Run(test.kind+"/"+test.input, func(t *testing.T) {
			got, err := renderScalar(json.RawMessage(test.input), test.kind, "call", "#/arguments/0")
			if test.valid {
				if err != nil || got != test.input {
					t.Fatalf("got %q, %v", got, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "E_TYPE call#/arguments/0:") {
				t.Fatalf("expected located type error, got %v", err)
			}
		})
	}
}

func TestReadJSONRejectsMalformedInput(t *testing.T) {
	for _, test := range []struct {
		name, data, want string
	}{
		{"duplicate", `{"interface_version":1,"arguments":[{"count":1,"count":2}]}`, "duplicate key"},
		{"duplicate envelope", `{"interface_version":2,"Interface_Version":1}`, "duplicate key"},
		{"trailing", `{"interface_version":1} {}`, "one JSON document"},
		{"unknown", `{"interface_version":1,"unrecognized":[]}`, "unknown field"},
		{"malformed", `{"interface_version":1,"arguments":[}`, "invalid character"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "call")
			if err := os.WriteFile(path, []byte(test.data), 0o600); err != nil {
				t.Fatal(err)
			}
			var value call
			err := readJSON(path, &value)
			if err == nil || !strings.Contains(err.Error(), "E_JSON") || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected %s, got %v", test.want, err)
			}
		})
	}
}

func TestRenderRecordRejectsUnknownAndMissingFields(t *testing.T) {
	records := map[string]record{"Score": {
		Name: "Score",
		Fields: []binding{
			{Name: "points", Type: "i32"}, {Name: "accepted", Type: "bool"},
		},
	}}
	for _, value := range []string{
		`{"points":40}`,
		`{"points":40,"accepted":false,"extra":0}`,
		`{"points":"40","accepted":false}`,
	} {
		if _, err := prepareValue(json.RawMessage(value), "Score", "call", "#/arguments/0", records); err == nil {
			t.Fatalf("accepted %s", value)
		}
	}
	value := json.RawMessage(`{"accepted":true,"points":40}`)
	got, err := prepareValue(value, "Score", "call", "#/arguments/0", records)
	if err != nil || got.source != "family_native.Score { points: 40, accepted: true }" {
		t.Fatalf("got %q, %v", got, err)
	}
}
