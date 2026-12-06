package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestMachineDiagnosticLocation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "данные.aev")
	d := frontendDiagnostic("Parse error: " + path + ": expected expression at line 2, column 12\n  print;\n  ^\n")
	if d.Code != "AEVIX_PARSE" || d.Source != path || d.Range == nil || d.Range.Start != (checkPosition{2, 12}) {
		t.Fatalf("incorrect parse diagnostic: %+v", d)
	}
	src := "error: undefined variable\n  --> " + path + ":3:7\n"
	known, unknown := semaDiagnostics(src, true), semaDiagnostics(src, false)
	if len(known) != 1 || known[0].Range == nil || known[0].Source != path {
		t.Fatalf("incorrect semantic location: %+v", known)
	}
	if len(unknown) != 1 || unknown[0].Range != nil || unknown[0].Source != "" {
		t.Fatalf("claimed uncertain semantic location: %+v", unknown)
	}
	d = frontendDiagnostic("Import error: module not found")
	if d.Code != "AEVIX_IMPORT" || d.Range != nil {
		t.Fatalf("incorrect import diagnostic: %+v", d)
	}
}

func TestDecodeNativeSemanticDiagnostics(t *testing.T) {
	absolute := filepath.Join(t.TempDir(), "данные.aev")
	out, err := json.Marshal(map[string]any{
		"diagnostics": []map[string]any{
			{"severity": "error", "message": "type error", "source": absolute, "line": 2, "column": 11},
			{"severity": "error", "message": "unknown origin", "source": "relative.aev", "line": 1, "column": 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	d, ok := decodeSemaDiagnostics(out)
	if !ok || len(d) != 2 || d[0].Source != absolute || d[0].Range == nil ||
		d[0].Range.Start != (checkPosition{2, 11}) || d[0].Range.Start != d[0].Range.End {
		t.Fatalf("misread checker output: %v, %#v", ok, d)
	}
	if d[1].Source != "" || d[1].Range != nil {
		t.Fatalf("invalid checker source was trusted: %#v", d[1])
	}
	if _, ok := decodeSemaDiagnostics([]byte("error: legacy text\n")); ok {
		t.Fatal("legacy output misidentified as structured diagnostics")
	}
}
