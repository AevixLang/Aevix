package main

import (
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
