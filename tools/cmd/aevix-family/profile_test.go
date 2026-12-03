package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestFormatProfilePrintsEmptyArgumentsAsArray(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.call")
	if err := os.WriteFile(path, []byte(`{"interface_version":1,"arguments":null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	if err := formatProfile(&stdout, path, contract{Version: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if got, want := stdout.String(), "{\n  \"interface_version\": 1,\n  \"arguments\": []\n}\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
